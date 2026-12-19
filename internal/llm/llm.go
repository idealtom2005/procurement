// Package llm 调大模型的接口（OpenAI 兼容格式，默认 DeepSeek）。
// 就是一次普通的 HTTP POST：发一串消息过去，收一条回答回来。
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Message 是一条消息。Role 说明是谁写的：
// system = 规矩，user = 用户说的话，assistant = 大模型的回答，tool = 我们执行工具的结果（第 3 章）。
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`   // assistant：模型想调哪些工具
	ToolCallID string     `json:"tool_call_id,omitempty"` // tool：这是对哪一次调用的回答

	// 思考型模型的思考过程。Kimi、MiniMax 要求多轮工具调用时原样带回去。Model 记下是哪个模型写的，
	// 只带回给同一个模型（见 outgoing）；它自己不发给对方，只存在我们的 Redis 里
	ReasoningContent string `json:"reasoning_content,omitempty"`
	Model            string `json:"model,omitempty"`
}

// outgoing 整理要发出去的消息：别的模型写的思考过程去掉，Model 这个自用字段也去掉。不改动传进来的切片。
func outgoing(msgs []Message, model string) []Message {
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		if m.Model != model {
			m.ReasoningContent = ""
		}
		m.Model = ""
		out[i] = m
	}
	return out
}

// Tool 是给模型看的"工具说明书"：名字、干什么用、参数（JSON Schema）。模型只看得到说明书，看不到代码。
type Tool struct {
	Type     string      `json:"type"` // 固定 "function"
	Function FunctionDef `json:"function"`
}

type FunctionDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema：有哪些参数、什么类型、哪些必填
}

// ToolCall 是模型回答里的"请帮我调这个工具"。模型自己不执行，只是写下函数名和参数。
type ToolCall struct {
	ID       string `json:"id"` // 回结果时用 tool_call_id 对上
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // 是一段 JSON 字符串，要我们自己解析；模型可能写错
	} `json:"function"`
}

type Client struct {
	baseURL, apiKey, model string
	http                   *http.Client
	sendUser               bool // 只有走网关才带用户名，直连大模型时不把公司的用户名发出去
}

// ViaGateway 告诉客户端：对面是 AI 网关，请求要带上用户名。
func (c *Client) ViaGateway() *Client {
	c.sendUser = true
	return c
}

func New(baseURL, apiKey, model string) *Client {
	// 大模型慢，超时给长一点（流式也算在内：从发请求到读完最后一块）；不设超时的话对方卡住我们就一直等
	return &Client{baseURL: baseURL, apiKey: apiKey, model: model, http: &http.Client{Timeout: 120 * time.Second}}
}

type chatRequest struct {
	Model         string         `json:"model"`
	Messages      []Message      `json:"messages"` // 每次都要把整段对话带上，对方不记得上一次
	Tools         []Tool         `json:"tools,omitempty"`
	Stream        bool           `json:"stream,omitempty"`
	StreamOptions *streamOptions `json:"stream_options,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"` // 流式时也在最后一块里给出 token 用量
}

type chatResponse struct {
	Choices []struct {
		Message Message `json:"message"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
}

// Usage 是这次用了多少 token（大模型按 token 收费，一个汉字大约不到 1 个）。
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`     // 发过去的
	CompletionTokens int `json:"completion_tokens"` // 生成的
}

type userKey struct{}

// WithUser 记下这次是替谁调大模型。走 AI 网关（projects/ai-gateway）时，网关按这个人计 token、查配额。
func WithUser(ctx context.Context, user string) context.Context {
	return context.WithValue(ctx, userKey{}, user)
}

type modelKey struct{}

// WithModel 这次用哪个模型（用户在对话框里选的）；不设就用配置里的默认模型。
func WithModel(ctx context.Context, model string) context.Context {
	return context.WithValue(ctx, modelKey{}, model)
}

func (c *Client) modelFor(ctx context.Context) string {
	if m, _ := ctx.Value(modelKey{}).(string); m != "" {
		return m
	}
	return c.model
}

// Models 有哪些模型可以选，第一个返回值是默认的。走网关时问网关（停用的、没填密钥的不会出现）；直连时只有默认那一个。
func (c *Client) Models(ctx context.Context) (string, []string, error) {
	if !c.sendUser {
		return c.model, []string{c.model}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/models", nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, &StatusError{Code: resp.StatusCode}
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", nil, err
	}
	ids := make([]string, len(out.Data))
	for i, d := range out.Data {
		ids[i] = d.ID
	}
	return c.model, ids, nil
}

// post 发请求，非 200 时把对方的错误信息带回来。Chat 和 ChatStream 共用。
func (c *Client) post(ctx context.Context, in chatRequest) (*http.Response, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if u, _ := ctx.Value(userKey{}).(string); u != "" && c.sendUser {
		req.Header.Set("X-Gateway-User", u)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调大模型: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, &StatusError{Code: resp.StatusCode, Body: string(msg)}
	}
	return resp, nil
}

// StatusError 大模型接口返回了非 200（第 7 章）：带上状态码，调用方据此判断要不要重试。
type StatusError struct {
	Code int
	Body string
}

// QuotaExceeded 网关说这个用户的额度用完了：不是故障，重试也没用。
func (e *StatusError) QuotaExceeded() bool {
	return e.Code == http.StatusForbidden && e.Reason() == "quota_exceeded"
}

// Reason 取出错误体里的 error.code，AI 网关用它说明是哪一种错（限流、余额不足、密钥不对……）。没有就是空。
func (e *StatusError) Reason() string {
	var b struct {
		Error struct {
			Code any `json:"code"` // 网关给的是字符串，别家可能给数字或 null
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(e.Body), &b)
	s, _ := b.Error.Code.(string)
	return s
}

func (e *StatusError) Error() string { return fmt.Sprintf("大模型返回 %d: %s", e.Code, e.Body) }

// Retryable 值不值得重试：限流（429）、对方服务端错误（5xx）、网络断了 → 可能是一时的，再试一次；
// key 错（401）、参数错（400）重试多少次都一样；我们自己超时或用户走了（ctx 结束）不重试。
func Retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code == http.StatusTooManyRequests || se.Code >= 500
	}
	return true // 连不上、连接被断开这类网络错误
}

// Chat 发一次请求，等整段回答生成完再返回。
// tools 传 nil 就是普通聊天。
func (c *Client) Chat(ctx context.Context, messages []Message, tools []Tool) (Message, Usage, error) {
	model := c.modelFor(ctx)
	resp, err := c.post(ctx, chatRequest{Model: model, Messages: outgoing(messages, model), Tools: tools})
	if err != nil {
		return Message{}, Usage{}, err
	}
	defer resp.Body.Close()
	var out chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Message{}, Usage{}, fmt.Errorf("解析大模型响应: %w", err)
	}
	if len(out.Choices) == 0 {
		return Message{}, Usage{}, fmt.Errorf("大模型没有返回内容")
	}
	ans := out.Choices[0].Message
	ans.Model = model
	return ans, out.Usage, nil
}

// chunk 是流式响应里的一块：只带"新增的那一点"（delta），不是完整回答。
type chunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"` // 思考型模型先吐思考过程，不给用户看
			ToolCalls        []struct {
				Index    int    `json:"index"` // 第几个调用：同一个调用的参数会分好几块送来，按 index 拼
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

// ChatStream 流式调用：对方每生成一小段就推过来，我们每收到一段就调一次 onDelta（比如转给浏览器）。
// 返回值是拼好的完整回答，和 Chat 一样，方便存进历史。
func (c *Client) ChatStream(ctx context.Context, messages []Message, tools []Tool, onDelta func(string)) (Message, Usage, error) {
	model := c.modelFor(ctx)
	resp, err := c.post(ctx, chatRequest{Model: model, Messages: outgoing(messages, model), Tools: tools, Stream: true,
		StreamOptions: &streamOptions{IncludeUsage: true}})
	if err != nil {
		return Message{}, Usage{}, err
	}
	defer resp.Body.Close()

	var full, reasoning strings.Builder
	var usage Usage
	var calls []ToolCall
	// 响应体是 SSE 格式：一行 "data: {json}"，块之间空一行，最后一行 "data: [DONE]"
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024) // 默认一行最多 64KB，放大一点
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue // 空行、注释行
		}
		if data == "[DONE]" {
			break
		}
		var ch chunk
		if err := json.Unmarshal([]byte(data), &ch); err != nil {
			return Message{}, Usage{}, fmt.Errorf("解析流式响应: %w", err)
		}
		if ch.Usage != nil {
			usage = *ch.Usage
		}
		if len(ch.Choices) == 0 {
			continue
		}
		d := ch.Choices[0].Delta
		reasoning.WriteString(d.ReasoningContent) // 不推给页面，只留着下一轮带回去
		if d.Content != "" {
			full.WriteString(d.Content)
			onDelta(d.Content)
		}
		// 工具调用也是一块一块来的：第一块带 id 和函数名，后面几块是参数 JSON 的片段，拼起来才完整
		for _, tc := range d.ToolCalls {
			for len(calls) <= tc.Index {
				calls = append(calls, ToolCall{Type: "function"})
			}
			if tc.ID != "" {
				calls[tc.Index].ID = tc.ID
			}
			calls[tc.Index].Function.Name += tc.Function.Name
			calls[tc.Index].Function.Arguments += tc.Function.Arguments
		}
	}
	if err := sc.Err(); err != nil {
		return Message{}, Usage{}, fmt.Errorf("读流式响应: %w", err) // 网络断了、ctx 取消
	}
	return Message{Role: "assistant", Content: full.String(), ToolCalls: calls, ReasoningContent: reasoning.String(), Model: model}, usage, nil
}
