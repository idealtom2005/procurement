package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// HealthHandler 给 Docker healthcheck 和 K8s 探针用，分两个问题：
//   - Live：进程还活着吗？不行就该重启它。
//   - Ready：能接请求吗？要连得上数据库。不行就先别派请求来，但不用重启，重启也修不好数据库。
//
// 它直接拿 *gorm.DB，不经过 service 和 repository：这是基础设施检查，没有业务逻辑。
type HealthHandler struct {
	db *gorm.DB
}

func NewHealthHandler(db *gorm.DB) *HealthHandler {
	return &HealthHandler{db: db}
}

// Live 只要能回答就算活着，不查数据库。
// 查了的话，数据库一抖动，K8s 会把所有副本一起重启，本来几秒就好的事变成整个系统不可用。
func (h *HealthHandler) Live(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Ready 能连上 MySQL 才算能接请求。不查 Redis、Kafka、ES：它们挂了，系统会降级，还能用。
func (h *HealthHandler) Ready(c *gin.Context) {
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
