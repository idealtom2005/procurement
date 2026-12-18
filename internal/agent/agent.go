package agent

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"procurement/internal/llm"
	"procurement/internal/service"
)

// SystemPrompt 系统提示词：身份、能做什么、规矩。规矩只是"叮嘱"，真正的限制在代码里（权限在工具里查，写库要用户确认）。
// 改这段之前先跑 go run ./cmd/eval 记下分数，改完再跑一遍比（6-4）。旧版本在 cmd/eval/prompt_v*.txt。
// 6-4 改过一次（v2 → v3）：加了"能从条款推出结论的先给结论"，预付款那题 10 次答对从 8 次到 10 次。
const SystemPrompt = `你是公司采购系统里的采购助手，帮员工查物料、查价格、起草采购申请。
做事方法：先想清楚要几步，每一步需要数据就调工具；一个工具的结果是下一个工具的参数时，按顺序调。
规矩：
- 公司数据只能来自工具结果，不许编造物料、价格、单号。工具返回 error 时如实告诉用户。
- 用户要买东西时：先查物料和价格，再调 draft_purchase_request 起草。你不能提交申请，只能起草；
  起草后告诉用户"请在下面的卡片上核对，点确认提交"，不要说已经提交。
- 用户问公司制度（审批权限、比价、紧急采购、付款、礼品等）时，先调 search_policy，只根据返回的条款回答，
  每个结论后面用括号注明出处，照抄工具给的 source，如（《采购管理制度》第十条）。
  条款没有直接提到、但能从条款推出结论的，先给结论（能 / 不能 / 要谁批），再说是从哪条怎么推出来的。
  例如条款写"审批人不得审批本人提交的采购申请"，用户问"我能批自己提的单吗"，就答"不能"。
  返回的条款和问题都不相关、推不出结论时，才说"采购制度里没有写这一点"，不要按常识猜。
- 回答简短，用中文，金额保留两位小数。`

// ErrTooManySteps 转到最大轮数还没结束（最后一轮已经不给工具，正常到不了这里，兜底用）。
var ErrTooManySteps = errors.New("转了太多轮还没办完，先停下：请把问题说得具体一些")

// Event 推给浏览器的一条事件：一段文字、调了什么工具、工具结果、结束、出错。
type Event struct {
	Type string `json:"type"` // delta / tool_call / tool_result / draft / done / error
	Text string `json:"text,omitempty"`
	Tool string `json:"tool,omitempty"`
	Args string `json:"args,omitempty"`
}

type Agent struct {
	llm      *llm.Client
	tools    *Tools
	maxSteps int
	prompt   string
}

func New(c *llm.Client, tools *Tools, maxSteps int) *Agent {
	return &Agent{llm: c, tools: tools, maxSteps: maxSteps, prompt: SystemPrompt}
}

// SetPrompt 换一版系统提示词。线上不用；评测（6-4）用它让新旧两版提示词跑同一批题。
func (a *Agent) SetPrompt(p string) { a.prompt = p }

// Run 是 Agent 循环：调模型 → 有 tool_calls 就执行、结果追加进 messages、再调模型 → 没有 tool_calls 就是最终回答。
// history 是从 Redis 读出的对话（6-3：摘要 + 最近几轮原文，含工具调用和结果），最后一条是这次的问题；
// by 是当前登录的人，工具都用它查数据。
// 返回这一次新产生的消息（模型的回答、工具结果），调用方把它们存回 Redis；出错时也返回已经产生的部分。
func (a *Agent) Run(ctx context.Context, by service.Caller, history []llm.Message, emit func(Event)) ([]llm.Message, error) {
	msgs := append([]llm.Message{{Role: "system", Content: a.prompt}}, history...)
	var out []llm.Message // 这次新产生的，不含给模型的临时提示

	for step := 1; step <= a.maxSteps; step++ {
		start := time.Now()
		tools := a.tools.Defs()
		if step == a.maxSteps {
			// 第 7 章：最后一轮不给工具，逼模型用已有结果给个回答，而不是转到上限直接报错
			tools = nil
			msgs = append(msgs, llm.Message{Role: "system", Content: "已经到最大步数，不能再调工具。请根据上面已有的结果直接回答；没办完的告诉用户还差什么。"})
		}
		ans, usage, err := a.chat(ctx, msgs, tools, emit)
		if err != nil {
			return out, err
		}
		slog.InfoContext(ctx, "agent step", "step", step, "tool_calls", len(ans.ToolCalls),
			"prompt_tokens", usage.PromptTokens, "completion_tokens", usage.CompletionTokens, "ms", time.Since(start).Milliseconds())

		msgs = append(msgs, ans) // 模型这一轮的回答（含 tool_calls）进历史，下一轮它才知道自己做过什么
		out = append(out, ans)
		if len(ans.ToolCalls) == 0 {
			return out, nil // 没要工具：这就是最终回答，循环结束
		}
		for _, tc := range ans.ToolCalls { // 一轮里模型可能同时要好几个工具
			emit(Event{Type: "tool_call", Tool: tc.Function.Name, Args: tc.Function.Arguments})
			result := a.tools.Execute(ctx, by, tc)
			slog.InfoContext(ctx, "agent tool", "tool", tc.Function.Name, "args", tc.Function.Arguments, "result_bytes", len(result))
			emit(Event{Type: "tool_result", Tool: tc.Function.Name, Text: short(result, 200)})
			if a.tools.NeedsConfirm(tc.Function.Name) && !isErr(result) {
				emit(Event{Type: "draft", Tool: tc.Function.Name, Text: result}) // 第 6 章：完整草稿给页面画确认卡片
			}
			toolMsg := llm.Message{Role: "tool", ToolCallID: tc.ID, Content: result}
			msgs = append(msgs, toolMsg)
			out = append(out, toolMsg)
		}
	}
	return out, ErrTooManySteps
}

// chat 调一次模型，失败了值得重试就再试一次（第 7 章）。
// 只在还没推出任何文字时重试：已经推了半句话再重来，页面上会出现两遍。
func (a *Agent) chat(ctx context.Context, msgs []llm.Message, tools []llm.Tool, emit func(Event)) (llm.Message, llm.Usage, error) {
	for attempt := 1; ; attempt++ {
		sent := false
		ans, usage, err := a.llm.ChatStream(ctx, msgs, tools, func(d string) {
			sent = true
			emit(Event{Type: "delta", Text: d}) // 第 2 章：边生成边推
		})
		if err == nil || attempt == 2 || sent || !llm.Retryable(err) {
			return ans, usage, err
		}
		slog.WarnContext(ctx, "agent llm retry", "attempt", attempt, "err", err)
		select {
		case <-time.After(time.Second): // 等一下再试，别立刻又撞上限流
		case <-ctx.Done():
			return ans, usage, ctx.Err()
		}
	}
}

func isErr(result string) bool { return strings.HasPrefix(result, `{"error"`) }

func short(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
