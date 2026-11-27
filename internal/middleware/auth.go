// Package middleware：挂在路由上、在 handler 之前跑的检查。
package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"

	"procurement/internal/apperr"
	"procurement/internal/auth"
	"procurement/internal/logger"
	"procurement/internal/model"
)

// Auth 回答"你是谁"：验 token，把 uid、角色、审批级别存进 c，给后面的中间件和 handler 用。
// 失败一律 401：没带、签名不对、过期，前端都是跳登录页。
func Auth(secret []byte) gin.HandlerFunc {
	// 外层启动时调用一次，返回的里层函数每个请求都跑；里层能用外层的 secret，这叫闭包
	return func(c *gin.Context) {
		raw, found := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !found {
			abort(c, apperr.ErrUnauthenticated)
			return
		}
		claims, err := auth.Parse(secret, raw)
		if err != nil {
			abort(c, apperr.ErrUnauthenticated)
			return
		}
		c.Set("userID", claims.UID)
		c.Set("role", claims.Role)
		c.Set("approvalLevel", claims.ApprovalLevel)
		c.Next()
	}
}

// Require 回答"这个角色能不能调这个接口"（功能权限）：只看 token 里的角色，不查库。
// 必须挂在 Auth 后面。"这张单是不是你的"要查数据才知道，在 service 里判断（数据权限）。
func Require(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		role := c.MustGet("role").(model.Role) // 类型断言：c 里存的是 any，取出来还原成 model.Role
		if !auth.Has(role, perm) {
			abort(c, apperr.ErrForbidden)
			return
		}
		c.Next()
	}
}

// abort 写错误响应并停止后面的中间件和 handler。和 handler.fail 的格式一致。
func abort(c *gin.Context, e *apperr.Error) {
	c.AbortWithStatusJSON(e.HTTP, apperr.Body(e, logger.RequestID(c.Request.Context())))
}
