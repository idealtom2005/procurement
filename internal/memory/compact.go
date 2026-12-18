package memory

import (
	"context"
	"fmt"
	"strings"

	"procurement/internal/llm"
)

// Compactor 管"超出窗口怎么办"（第 2 章）：最近几轮原样留着，更早的让模型压成一段摘要。
type Compactor struct {
	llm       *llm.Client
	maxChars  int // 存的消息总字数超过它才压缩（字数粗略当 token 用，一个汉字约一个 token）
	keepTurns int // 压缩时原样留下最近几轮（一轮 = 从一条 user 消息到下一条 user 之前）
}

func NewCompactor(c *llm.Client, maxChars, keepTurns int) *Compactor {
	return &Compactor{llm: c, maxChars: maxChars, keepTurns: keepTurns}
}

// Context 拼出发给模型的历史：有摘要就先放一条摘要，再放最近的原文。
func Context(summary string, msgs []llm.Message) []llm.Message {
	if summary == "" {
		return msgs
	}
	head := llm.Message{Role: "system", Content: "前面对话的摘要（更早的原文已省略，需要细节就重新调工具查）：\n" + summary}
	return append([]llm.Message{head}, msgs...)
}

// Size 消息总字数：文字 + 工具参数。
func Size(msgs []llm.Message) int {
	n := 0
	for _, m := range msgs {
		n += len([]rune(m.Content))
		for _, tc := range m.ToolCalls {
			n += len([]rune(tc.Function.Arguments))
		}
	}
	return n
}

// Split 找切点：只在某条 user 消息前面切，保证一次工具调用（assistant 的 tool_calls 和对应的 tool 结果）不会被切成两半——
// 只剩 tool 结果、前面没有对应的 tool_calls，接口会直接报 400。返回 -1 表示不用切。
func (c *Compactor) Split(msgs []llm.Message) int {
	if Size(msgs) <= c.maxChars {
		return -1
	}
	var users []int
	for i, m := range msgs {
		if m.Role == "user" {
			users = append(users, i)
		}
	}
	if len(users) <= c.keepTurns {
		return -1 // 轮数本来就不多（可能是一次工具结果特别大），不压
	}
	return users[len(users)-c.keepTurns]
}

// Compact 把旧摘要和要扔掉的那段原文一起交给模型，写一段新摘要。
func (c *Compactor) Compact(ctx context.Context, oldSummary string, old []llm.Message) (string, error) {
	var b strings.Builder
	if oldSummary != "" {
		b.WriteString("【之前的摘要】\n" + oldSummary + "\n\n")
	}
	b.WriteString("【新的对话】\n")
	for _, m := range old {
		switch {
		case m.Role == "user":
			b.WriteString("用户：" + m.Content + "\n")
		case m.Role == "assistant" && len(m.ToolCalls) > 0:
			for _, tc := range m.ToolCalls {
				fmt.Fprintf(&b, "助手调用工具 %s(%s)\n", tc.Function.Name, tc.Function.Arguments)
			}
		case m.Role == "assistant":
			b.WriteString("助手：" + m.Content + "\n")
		case m.Role == "tool":
			b.WriteString("工具结果：" + cut(m.Content, 300) + "\n") // 工具结果往往很长，摘要只要结论
		}
	}
	ans, _, err := c.llm.Chat(ctx, []llm.Message{
		{Role: "system", Content: summaryPrompt},
		{Role: "user", Content: b.String()},
	}, nil)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(ans.Content), nil
}

// 摘要要留什么：后面还会用到的事实（要买什么、几台、预算、查到的价格和单号、用户的决定），客套话不留。
const summaryPrompt = `你在给采购助手的对话做摘要，摘要会代替原文给助手看。
把【之前的摘要】和【新的对话】合成一段新摘要，不超过 200 字，用要点列出：
- 用户要办什么事、具体要求（物料、数量、预算、时间）
- 查到的关键数据（物料 ID、价格、单号），原样保留数字
- 已经做了什么、用户做了什么决定、还没办完什么
不写客套话，不编原文里没有的内容。`

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
