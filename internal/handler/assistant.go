package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"

	"procurement/internal/agent"
	"procurement/internal/apperr"
	"procurement/internal/llm"
	"procurement/internal/memory"
	"procurement/internal/model"
)

// AssistantHandler 采购助手（6-2）：POST /assistant/chat，回答用 SSE 一段一段推回去。
// 6-3：对话存在服务端 Redis（memory.Store），前端只传对话 ID 和这一句话；太长了压成摘要（memory.Compactor）。
type AssistantHandler struct {
	llm     *llm.Client
	agent   *agent.Agent // nil 表示没配 LLM_API_KEY
	store   *memory.Store
	compact *memory.Compactor
	users   userGetter
}

// userGetter 按 id 查用户。token 里只有 id，AI 网关按用户名计 token，所以要查一下名字。
type userGetter interface {
	GetByID(ctx context.Context, id uint64) (*model.User, error)
}

func NewAssistantHandler(l *llm.Client, a *agent.Agent, s *memory.Store, c *memory.Compactor, u userGetter) *AssistantHandler {
	return &AssistantHandler{llm: l, agent: a, store: s, compact: c, users: u}
}

type chatReq struct {
	ConversationID string `json:"conversation_id" binding:"required"` // 前端开新对话时生成（UUID）
	Message        string `json:"message" binding:"required"`
	Model          string `json:"model"` // 用哪个模型，不填用默认的；能不能用由网关判断
}

var modelRe = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,64}$`)

var convIDRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

func (h *AssistantHandler) Chat(c *gin.Context) {
	if h.agent == nil {
		fail(c, apperr.Unavailable("助手没有配置大模型（LLM_API_KEY）"))
		return
	}
	var req chatReq
	if !bindJSON(c, &req) {
		return
	}
	// 对话 ID 要拼进 Redis 的 key，只收字母数字和横线；一句话不超过 2000 字（token 就是钱）
	if !convIDRe.MatchString(req.ConversationID) || len([]rune(req.Message)) > 2000 {
		fail(c, apperr.BadRequest("conversation_id 是 8～64 位字母数字或横线，message 不超过 2000 字"))
		return
	}
	if req.Model != "" && !modelRe.MatchString(req.Model) {
		fail(c, apperr.BadRequest("模型名不对"))
		return
	}
	by := caller(c)
	user, err := h.users.GetByID(c, by.ID)
	if err != nil {
		fail(c, err)
		return
	}
	// 6-3 第 1 章：历史从 Redis 读，不再信前端传来的历史（前端想伪造 system、tool 消息也无从下手）
	summary, old, err := h.store.Load(c, by.ID, req.ConversationID)
	if err != nil {
		fail(c, apperr.Unavailable("读对话记录失败，请稍后再试"))
		return
	}
	userMsg := llm.Message{Role: "user", Content: req.Message}
	history := memory.Context(summary, append(old, userMsg))

	// 从这里开始是 SSE：状态码 200 已经发出去，之后出错只能用 error 事件告诉前端
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no") // 告诉 nginx 这个响应不要缓冲（和 nginx.conf 的 proxy_buffering off 双保险）
	c.Status(200)

	emit := func(e agent.Event) {
		b, _ := json.Marshal(e)
		fmt.Fprintf(c.Writer, "data: %s\n\n", b)
		c.Writer.Flush()
	}
	// 整次对话最多 90 秒；用户关掉页面时 c.Request.Context() 会被取消，调模型的请求也跟着停
	ctx, cancel := context.WithTimeout(llm.WithUser(c.Request.Context(), user.Username), 90*time.Second)
	defer cancel()
	ctx = llm.WithModel(ctx, req.Model)
	out, err := h.agent.Run(ctx, by, history, emit)
	errText := ""
	if err != nil {
		slog.WarnContext(ctx, "assistant failed", "err", err)
		errText = userMessage(err)
		emit(agent.Event{Type: "error", Text: errText})
	}
	// 这一轮的问题、工具调用和结果、回答都存回去（出错时存已经产生的部分）。
	// 用 WithoutCancel：用户中途关了页面，已经发生的对话也要存下来
	save := context.WithoutCancel(ctx)
	if err := h.store.Append(save, by.ID, req.ConversationID, append([]llm.Message{userMsg}, out...)...); err != nil {
		slog.WarnContext(ctx, "assistant save failed", "err", err)
	}
	// 给人看的另存一份，历史列表点开时用（不会被压缩成摘要）
	question := memory.Turn{Role: "user", Content: req.Message}
	if err := h.store.Record(save, by.ID, req.ConversationID, question, memory.Reply(out, errText)); err != nil {
		slog.WarnContext(ctx, "assistant record failed", "err", err)
	}
	emit(agent.Event{Type: "done"})
	h.maybeCompact(save, by.ID, req.ConversationID)
}

// Models GET /assistant/models：对话框里能选哪些模型，default 是没选时用的。
func (h *AssistantHandler) Models(c *gin.Context) {
	if h.agent == nil {
		ok(c, gin.H{"default": "", "models": []string{}})
		return
	}
	def, models, err := h.llm.Models(c.Request.Context())
	if err != nil {
		slog.WarnContext(c, "assistant models failed", "err", err)
		fail(c, apperr.Unavailable("读模型列表失败，AI 网关可能没启动"))
		return
	}
	ok(c, gin.H{"default": def, "models": models})
}

// Conversations GET /assistant/conversations：我最近的对话（新的在前），右侧面板的"历史"列表。
// 只读 Redis，不调模型，没配 LLM_API_KEY 也能看。
func (h *AssistantHandler) Conversations(c *gin.Context) {
	list, err := h.store.List(c, caller(c).ID)
	if err != nil {
		fail(c, apperr.Unavailable("读对话列表失败，请稍后再试"))
		return
	}
	ok(c, list)
}

// History GET /assistant/conversations/:id：一段对话的全部记录，点开历史对话、刷新页面时用。
// 用户 ID 取自登录 token，拿到别人的对话 ID 也只会读到空的。
func (h *AssistantHandler) History(c *gin.Context) {
	cid := c.Param("id")
	if !convIDRe.MatchString(cid) {
		fail(c, apperr.BadRequest("对话 ID 是 8～64 位字母数字或横线"))
		return
	}
	turns, err := h.store.History(c, caller(c).ID, cid)
	if err != nil {
		fail(c, apperr.Unavailable("读对话记录失败，请稍后再试"))
		return
	}
	ok(c, turns)
}

// maybeCompact 第 2 章：存的对话超过上限就把旧的压成摘要。放在 done 之后做，用户已经看到回答了，不用等它；
// 但仍在这个请求里做完（前端等流结束才能发下一句），避免和下一句同时改这段对话。
func (h *AssistantHandler) maybeCompact(ctx context.Context, uid uint64, cid string) {
	summary, msgs, err := h.store.Load(ctx, uid, cid)
	if err != nil {
		return
	}
	cut := h.compact.Split(msgs)
	if cut < 0 {
		return
	}
	start := time.Now()
	newSummary, err := h.compact.Compact(ctx, summary, msgs[:cut])
	if err != nil { // 压缩失败不影响对话：原文还在，下次再压
		slog.WarnContext(ctx, "assistant compact failed", "err", err)
		return
	}
	if err := h.store.Replace(ctx, uid, cid, newSummary, msgs[cut:]); err != nil {
		slog.WarnContext(ctx, "assistant compact save failed", "err", err)
		return
	}
	slog.InfoContext(ctx, "assistant compacted", "before_chars", memory.Size(msgs), "after_chars", memory.Size(msgs[cut:])+len([]rune(newSummary)),
		"dropped_msgs", cut, "ms", time.Since(start).Milliseconds())
}

// userMessage 把内部错误翻成给用户看的话（第 7 章）：原始错误只进日志，
// 不把大模型接口的报错原文（可能带内部地址、key 的提示）推给浏览器。
func userMessage(err error) string {
	var se *llm.StatusError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "超过 90 秒还没办完，先停下了。可以把问题说得具体一些再试。"
	case errors.As(err, &se) && se.QuotaExceeded():
		return "你在这个模型上的额度用完了。可以换另一家的模型，或者联系管理员。"
	case errors.As(err, &se) && se.Code == 404:
		return "这个模型现在不能用，请换一个。"
	case errors.As(err, &se) && se.Code == 429:
		return "这个模型的服务商限流了（每分钟能调的次数有限），不是你的额度用完。等一分钟再试，或者换一个模型。"
	case errors.As(err, &se) && se.Reason() == "upstream_balance":
		return "这个模型的服务商账号余额不足。请换一个模型，并告诉管理员充值。"
	case errors.As(err, &se) && (se.Reason() == "upstream_auth" || se.Reason() == "provider_not_configured"):
		return "这个模型的 API 密钥没填或不对。请换一个模型，并告诉管理员。"
	case errors.As(err, &se) && se.Reason() == "upstream_timeout":
		return "这个模型太久没有回答。请稍后再试，或者换一个模型。"
	case errors.As(err, &se) && (se.Code == 401 || se.Code == 403):
		return "助手的大模型配置有误，请联系管理员。"
	case errors.Is(err, agent.ErrTooManySteps):
		return err.Error()
	default:
		return "助手暂时不可用，请稍后再试。"
	}
}
