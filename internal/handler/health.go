package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// HealthHandler 给负载均衡、Docker healthcheck、K8s 探针用：服务活着、能连上数据库才算健康。
// 它直接拿 *gorm.DB，不经过 service 和 repository：这是基础设施检查，没有业务逻辑。
type HealthHandler struct {
	db *gorm.DB
}

func NewHealthHandler(db *gorm.DB) *HealthHandler {
	return &HealthHandler{db: db}
}

func (h *HealthHandler) Check(c *gin.Context) {
	// 最多等 1 秒。数据库卡住时健康检查也要快速返回，不能把探针一起拖住
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
	defer cancel()

	sqlDB, err := h.db.DB()
	if err == nil {
		err = sqlDB.PingContext(ctx)
	}
	if err != nil {
		slog.ErrorContext(ctx, "health check: mysql ping failed", "err", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "down", "mysql": "down"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "mysql": "ok"})
}
