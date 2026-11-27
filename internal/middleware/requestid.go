package middleware

import (
	"crypto/rand"
	"regexp"

	"github.com/gin-gonic/gin"

	"procurement/internal/logger"
)

// HeaderRequestID 是请求头和响应头里 request id 的名字（业内通用写法）。
const HeaderRequestID = "X-Request-ID"

// 上游传来的 id 只收字母、数字、横线、下划线，最长 64：防止有人塞换行或超长字符串弄乱日志
var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// RequestID 给每个请求一个编号，必须挂在最前面：后面的每一站（包括 Recovery）都要用它。
//  1. 上游（网关、前端）带了 X-Request-ID 就沿用，这样一次操作跨多个服务也能用同一个 id 串起来；没带就生成
//  2. 放进 ctx：之后用 slog.XxxContext(ctx, ...) 打的日志自动带 request_id（见 logger.ctxHandler）
//  3. 写进响应头：前端报错时把它带上，后端拿它搜日志
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(HeaderRequestID)
		if !validID.MatchString(id) {
			id = rand.Text() // 26 位随机字符串（crypto/rand，Go 1.24 起有）
		}
		// c.Request.Context() 是这个请求的 ctx；派生一个带 id 的新 ctx 换回去，后面的 handler、service、GORM 都拿到它
		c.Request = c.Request.WithContext(logger.WithRequestID(c.Request.Context(), id))
		c.Header(HeaderRequestID, id)
		c.Next()
	}
}
