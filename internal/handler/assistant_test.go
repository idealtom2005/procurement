package handler

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"procurement/internal/llm"
)

// 页面上的报错要说清原因：额度用完、限流、余额不足是三回事，用户该做的也不一样。
func TestUserMessage(t *testing.T) {
	gw := func(status int, code string) error {
		return fmt.Errorf("调用失败: %w", &llm.StatusError{Code: status, Body: `{"error":{"code":"` + code + `","message":"x"}}`})
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{gw(403, "quota_exceeded"), "额度用完"},
		{gw(429, "upstream_rate_limit"), "限流"},
		{gw(502, "upstream_balance"), "余额不足"},
		{gw(502, "upstream_auth"), "密钥"},
		{gw(503, "provider_not_configured"), "密钥"},
		{gw(504, "upstream_timeout"), "太久没有回答"},
		{gw(404, "model_not_found"), "换一个"},
		{gw(403, "other"), "配置有误"},
		{&llm.StatusError{Code: 500, Body: `{"error":{"code":null}}`}, "暂时不可用"},
		{errors.New("连不上"), "暂时不可用"},
	} {
		if got := userMessage(c.err); !strings.Contains(got, c.want) {
			t.Errorf("%v → %q，应该提到 %q", c.err, got, c.want)
		}
	}
}
