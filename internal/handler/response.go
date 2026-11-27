package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"procurement/internal/apperr"
	"procurement/internal/logger"
)

// 统一返回格式 {code, msg, data}（design.md 第 6 节）。所有 handler 都只通过 ok / fail 写响应。

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "ok", "data": data})
}

func fail(c *gin.Context, err error) {
	ctx := c.Request.Context()
	var ae *apperr.Error
	// errors.As：顺着 %w 包装的链往里找，找到 *apperr.Error 类型的就取出来放进 ae
	if !errors.As(err, &ae) {
		// 不认识的错误：日志里记完整原因（ErrorContext 会自动带上 request_id），给前端只说"服务器内部错误"
		slog.ErrorContext(ctx, "internal error", "path", c.FullPath(), "err", err)
		ae = apperr.ErrInternal
	}
	c.JSON(ae.HTTP, apperr.Body(ae, logger.RequestID(ctx)))
}

// userID 取 Auth 中间件存进 c 的当前用户 id。
func userID(c *gin.Context) uint64 { return c.GetUint64("userID") }
