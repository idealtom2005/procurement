package middleware

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

// AccessLog 每个请求结束时打一条结构化日志，替换 gin.Logger()。
// 字段固定（方法、路径、状态码、耗时、uid），日志系统能按字段搜，比如"status=500 且 uid=3"。
// 挂在 RequestID 后面、Recovery 前面：panic 被 Recovery 改成 500 以后才回到这里，所以也会记下来。
func AccessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next() // 先让后面的中间件和 handler 跑完，回到这里时状态码、uid 都有了

		status := c.Writer.Status()
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError // 5xx 是服务端的问题，要有人看；4xx 是请求本身不对，照常记
		}
		// LogAttrs 比 Log(..., "k", v) 少一次类型判断，访问日志每个请求都打，用它
		slog.LogAttrs(c.Request.Context(), level, "access",
			slog.String("method", c.Request.Method),
			slog.String("path", c.Request.URL.Path),
			slog.Int("status", status),
			slog.Int64("latency_ms", time.Since(start).Milliseconds()),
			slog.Uint64("uid", c.GetUint64("userID")), // Auth 存的；没登录（登录接口、401）是 0
			slog.String("ip", c.ClientIP()),
		)
	}
}
