package router

import (
	"github.com/gin-gonic/gin"

	"procurement/internal/handler"
)

// Handlers 收集所有 handler，main 组装好以后一次传进来。
// 以后每加一个模块（登录、用户、供应商……）就在这里加一个字段。
type Handlers struct {
	Health *handler.HealthHandler
}

// New 是全部路由的唯一登记处：看这一个文件就知道有哪些接口、每个接口经过哪些中间件。
func New(mode string, h Handlers) *gin.Engine {
	gin.SetMode(mode)

	r := gin.New()
	// 不信任任何代理：c.ClientIP() 只看 TCP 连接的对端地址，不看客户端能随便伪造的 X-Forwarded-For。
	// 以后放到 Nginx 后面，就改成只信任 Nginx 的地址
	_ = r.SetTrustedProxies(nil)
	r.Use(gin.Recovery()) // 模块 2 换成自己的：request id、访问日志、统一格式的 Recovery

	r.GET("/healthz", h.Health.Check)

	// 模块 4、5：/api/v1 路由组，登录接口公开，其余接口挂鉴权和权限中间件

	return r
}
