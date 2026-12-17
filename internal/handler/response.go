package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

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

// pageArgs 取分页参数 ?page=1&size=20：page 至少 1，size 1～100，超出就用 20（防止一次拉几万行）。
func pageArgs(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	return page, size
}

// okList 列表接口统一返回 {list, total, page, size}。
func okList(c *gin.Context, list any, total int64, page, size int) {
	ok(c, gin.H{"list": list, "total": total, "page": page, "size": size})
}

// bindJSON 解析请求体，失败直接回 400，返回 false 让 handler 结束。
func bindJSON(c *gin.Context, req any) bool {
	if err := c.ShouldBindJSON(req); err != nil {
		fail(c, apperr.BadRequest("参数错误: "+err.Error()))
		return false
	}
	return true
}
