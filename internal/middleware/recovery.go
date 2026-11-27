package middleware

import (
	"log/slog"
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"procurement/internal/apperr"
)

// Recovery 兜住 handler 里的 panic，替换 gin.Recovery()：
//   - 前端照样拿到统一格式 {code:50000, msg, request_id}，不是空响应
//   - 调用栈写进 slog，和这个请求的其他日志带同一个 request_id
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		// defer 的函数在 c.Next() 返回或 panic 时都会跑；recover() 只在 defer 里有用，拿到 panic 的值并让程序继续
		defer func() {
			if r := recover(); r != nil {
				slog.ErrorContext(c.Request.Context(), "panic recovered",
					"panic", r, "stack", string(debug.Stack()))
				abort(c, apperr.ErrInternal)
			}
		}()
		c.Next()
	}
}
