package logger

import (
	"fmt"
	"log/slog"
	"os"
)

// New 按配置创建 slog.Logger：level 决定最低输出级别，format 决定输出成文本还是 JSON。
// 模块 2 会在这里包一层自己的 Handler，让每条日志自动带上 request_id。
func New(level, format string) (*slog.Logger, error) {
	var lv slog.Level
	// UnmarshalText 把 "debug"、"INFO" 这样的字符串转成 slog.Level，大小写都行
	if err := lv.UnmarshalText([]byte(level)); err != nil {
		return nil, fmt.Errorf("日志级别 %q 不认识: %w", level, err)
	}

	opts := &slog.HandlerOptions{Level: lv}

	var h slog.Handler
	switch format {
	case "json":
		h = slog.NewJSONHandler(os.Stdout, opts)
	default:
		h = slog.NewTextHandler(os.Stdout, opts)
	}
	return slog.New(h), nil
}
