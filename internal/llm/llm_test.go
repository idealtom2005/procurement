package llm

import (
	"context"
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
