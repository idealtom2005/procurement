package logger

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// New 按配置创建 slog.Logger：level 决定最低输出级别，format 决定输出成文本还是 JSON。
// 外面包一层 ctxHandler：日志用 ...Context(ctx, ...) 打时，自动带上 ctx 里的 request_id。
func New(level, format string) (*slog.Logger, error) {
	var lv slog.Level
	// UnmarshalText 把 "debug"、"INFO" 这样的字符串转成 slog.Level，大小写都行
	if err := lv.UnmarshalText([]byte(level)); err != nil {
		return nil, fmt.Errorf("日志级别 %q 不认识: %w", level, err)
	}

	opts := &slog.HandlerOptions{Level: lv, ReplaceAttr: redact}

	var h slog.Handler
	switch format {
	case "json":
		h = slog.NewJSONHandler(os.Stdout, opts)
	default:
		h = slog.NewTextHandler(os.Stdout, opts)
	}
	return slog.New(ctxHandler{h}), nil
}

// redact 是日志脱敏的兜底（4-2）：每个字段写出去之前都经过它，按字段名打码。
// 只认字段名，挡不住把手机号拼进 msg 字符串里的写法，所以规矩仍然是敏感信息不进日志。
func redact(groups []string, a slog.Attr) slog.Attr {
	key := strings.ToLower(a.Key)
	switch {
	case key == "password" || key == "password_hash" || key == "token" || key == "authorization":
		return slog.String(a.Key, "***")
	case strings.Contains(key, "phone"):
		return slog.String(a.Key, maskPhone(a.Value.String()))
	}
	return a
}

// maskPhone 留前 3 位和后 4 位：13800001234 → 138****1234，够人认出是哪个号，又拿不到完整号码。
func maskPhone(s string) string {
	if len(s) < 7 {
		return "***"
	}
	return s[:3] + "****" + s[len(s)-4:]
}

// ctxKey 是放进 context 的键。用自己定义的类型，别的包就算也用字符串 "request_id" 当键也不会撞上。
type ctxKey struct{}

// WithRequestID 返回一个带上 request id 的新 ctx（ctx 不能改，只能派生新的）。
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// RequestID 从 ctx 里取 request id，没有就返回 ""。
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}

// ctxHandler 包住真正写日志的 Handler：每条日志写出去之前，从 ctx 里取 request_id 加上去。
// 嵌入 slog.Handler，Enabled 等方法直接用里面那个的，只改写 Handle。
type ctxHandler struct{ slog.Handler }

func (h ctxHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := RequestID(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, r)
}

// WithAttrs / WithGroup 会返回新的 Handler，要再包一层，不然 log.With(...) 以后就丢了 request_id。
func (h ctxHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return ctxHandler{h.Handler.WithAttrs(attrs)}
}

func (h ctxHandler) WithGroup(name string) slog.Handler {
	return ctxHandler{h.Handler.WithGroup(name)}
}
