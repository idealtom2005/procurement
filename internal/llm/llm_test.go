package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 第 7 章：哪些错误值得重试。
func TestRetryable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"限流 429", &StatusError{Code: 429}, true},
		{"对方 503", &StatusError{Code: 503}, true},
		{"key 错 401", &StatusError{Code: 401}, false},
		{"参数错 400", &StatusError{Code: 400}, false},
		{"我们自己超时", fmt.Errorf("读流式响应: %w", context.DeadlineExceeded), false},
		{"用户关了页面", context.Canceled, false},
		{"连不上", errors.New("dial tcp: connection refused"), true},
	}
	for _, c := range cases {
		if got := Retryable(c.err); got != c.want {
			t.Errorf("%s: Retryable = %v, want %v", c.name, got, c.want)
		}
	}
}

// 走 AI 网关才带用户名；额度用完是 403，不重试，并且和"密钥配错"的 403 分得开。
func TestGateway(t *testing.T) {
	var gotUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser = r.Header.Get("X-Gateway-User")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"quota_exceeded","message":"额度不够了"}}`)
	}))
	defer srv.Close()
	ctx := WithUser(context.Background(), "zhangsan")
	if _, _, err := New(srv.URL, "k", "m").Chat(ctx, nil, nil); err == nil || gotUser != "" {
		t.Errorf("直连时不该带用户名，带了 %q（err=%v）", gotUser, err)
	}
	_, _, err := New(srv.URL, "k", "m").ViaGateway().Chat(ctx, nil, nil)
	if gotUser != "zhangsan" {
		t.Errorf("走网关应该带用户名，得到 %q", gotUser)
	}
	var se *StatusError
	if !errors.As(err, &se) || !se.QuotaExceeded() || Retryable(err) {
		t.Errorf("额度用完应该认得出、不重试：%v", err)
	}
	if (&StatusError{Code: 403, Body: "forbidden"}).QuotaExceeded() {
		t.Error("别的 403 不该算额度用完")
	}
}

// 换模型：请求里用选的模型；思考过程只带回给写它的那个模型，自用的 model 字段不发出去。
func TestSwitchModel(t *testing.T) {
	var got struct {
		Model    string           `json:"model"`
		Messages []map[string]any `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Messages = nil
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"想一\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"reasoning_content\":\"想\",\"content\":\"好\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(srv.URL, "k", "a")
	history := []Message{
		{Role: "assistant", Content: "1", ReasoningContent: "a 的思考", Model: "a"},
		{Role: "assistant", Content: "2", ReasoningContent: "b 的思考", Model: "b"},
	}
	ans, _, err := c.ChatStream(WithModel(context.Background(), "b"), history, nil, func(string) {})
	if err != nil || ans.Content != "好" || ans.ReasoningContent != "想一想" || ans.Model != "b" {
		t.Errorf("回答不对：%+v %v", ans, err)
	}
	if got.Model != "b" || got.Messages[0]["reasoning_content"] != nil || got.Messages[1]["reasoning_content"] != "b 的思考" {
		t.Errorf("发出去的不对：%+v", got)
	}
	if _, has := got.Messages[0]["model"]; has || history[0].ReasoningContent == "" {
		t.Error("自用字段发出去了，或者改动了原来的历史")
	}
	if _, _, err := c.ChatStream(context.Background(), history, nil, func(string) {}); err != nil || got.Model != "a" {
		t.Errorf("没选时应该用默认模型，用了 %q %v", got.Model, err)
	}
}
