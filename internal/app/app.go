// Package app 把各层组装成一个 HTTP 处理器。server 和 demo 都调它，保证演示跑的就是真实的那套路由和中间件。
package app

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"procurement/internal/config"
	"procurement/internal/handler"
	"procurement/internal/middleware"
	"procurement/internal/repository"
	"procurement/internal/router"
	"procurement/internal/service"
)

// New 从底层往上构造，每一层只依赖它下面那一层：repository → service → handler → router。
func New(cfg *config.Config, gdb *gorm.DB) *gin.Engine {
	secret := []byte(cfg.Auth.Secret)

	userRepo := repository.NewUserRepository(gdb)
	prRepo := repository.NewPRRepository(gdb)
	poRepo := repository.NewPORepository(gdb)
	materialRepo := repository.NewMaterialRepository(gdb)
	supplierRepo := repository.NewSupplierRepository(gdb)

	authSvc := service.NewAuthService(userRepo, secret, cfg.Auth.TokenTTL)
	prSvc := service.NewPRService(gdb, prRepo, materialRepo)
	poSvc := service.NewPOService(gdb, prRepo, poRepo, materialRepo, supplierRepo)
	// go-redis 的客户端第一次用到时才建连接，这里不会连 Redis
	// 缓存只是加速：Redis 慢了或挂了要快速失败、改查数据库，所以超时设短、不重试
	// （默认连不上要重试 5 次、命令再重试 3 次，实测 Redis 挂掉后每个请求 244ms）
	rdb := redis.NewClient(&redis.Options{
		Addr:          cfg.Redis.Addr,
		DialTimeout:   100 * time.Millisecond,
		ReadTimeout:   100 * time.Millisecond,
		WriteTimeout:  100 * time.Millisecond,
		DialerRetries: 1,
		MaxRetries:    -1, // -1 才是不重试，0 表示用默认的 3 次
	})
	supplierSvc := service.NewSupplierService(supplierRepo, rdb, cfg.Redis.TTL, cfg.Redis.NullTTL)

	// 幂等键留 24 小时：覆盖连点、网络重试、用户隔天刷新页面再点
	idem := middleware.Idempotent(rdb, 24*time.Hour)

	return router.New(cfg.Server.Mode, secret, idem, router.Handlers{
		Health:   handler.NewHealthHandler(gdb),
		Auth:     handler.NewAuthHandler(authSvc),
		PR:       handler.NewPRHandler(prSvc),
		PO:       handler.NewPOHandler(poSvc),
		Supplier: handler.NewSupplierHandler(supplierSvc),
	})
}
