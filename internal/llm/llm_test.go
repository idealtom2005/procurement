package llm

import (
	"context"
	"errors"
	"fmt"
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
