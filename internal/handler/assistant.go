package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"procurement/internal/agent"
	"procurement/internal/apperr"
	"procurement/internal/llm"
)

// AssistantHandler 采购助手（6-2）：POST /assistant/chat，回答用 SSE 一段一段推回去。
type AssistantHandler struct {
	agent *agent.Agent // nil 表示没配 LLM_API_KEY
}

func NewAssistantHandler(a *agent.Agent) *AssistantHandler { return &AssistantHandler{agent: a} }

type chatReq struct {
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages" binding:"required"`
}

func (h *AssistantHandler) Chat(c *gin.Context) {
	if h.agent == nil {
		fail(c, apperr.Unavailable("助手没有配置大模型（LLM_API_KEY）"))
		return
	}
	var req chatReq
	if !bindJSON(c, &req) {
		return
	}
	// 前端传来的历史不可信：只收 user、assistant 两种（不让它伪造 system、tool），条数和长度有上限（token 就是钱）
	if n := len(req.Messages); n == 0 || n > 20 || req.Messages[n-1].Role != "user" {
		fail(c, apperr.BadRequest("消息 1～20 条，最后一条要是用户的问题"))
		return
	}
	history := make([]llm.Message, 0, len(req.Messages))
	for _, m := range req.Messages {
		if (m.Role != "user" && m.Role != "assistant") || len([]rune(m.Content)) > 2000 {
			fail(c, apperr.BadRequest("消息只能是 user / assistant，每条不超过 2000 字"))
			return
		}
		history = append(history, llm.Message{Role: m.Role, Content: m.Content})
	}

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
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	if err := h.agent.Run(ctx, caller(c), history, emit); err != nil {
		slog.WarnContext(ctx, "assistant failed", "err", err)
		emit(agent.Event{Type: "error", Text: userMessage(err)})
	}
	emit(agent.Event{Type: "done"})
}

// userMessage 把内部错误翻成给用户看的话（第 7 章）：原始错误只进日志，
// 不把大模型接口的报错原文（可能带内部地址、key 的提示）推给浏览器。
func userMessage(err error) string {
	var se *llm.StatusError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "超过 90 秒还没办完，先停下了。可以把问题说得具体一些再试。"
	case errors.As(err, &se) && (se.Code == 401 || se.Code == 403):
		return "助手的大模型配置有误，请联系管理员。"
	case errors.Is(err, agent.ErrTooManySteps):
		return err.Error()
	default:
		return "助手暂时不可用，请稍后再试。"
	}
}
