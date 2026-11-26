// Package app 把各层组装成一个 HTTP 处理器。server 和 demo 都调它，保证演示跑的就是真实的那套路由和中间件。
package app

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"procurement/internal/config"
	"procurement/internal/handler"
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

	return router.New(cfg.Server.Mode, secret, router.Handlers{
		Health: handler.NewHealthHandler(gdb),
		Auth:   handler.NewAuthHandler(authSvc),
		PR:     handler.NewPRHandler(prSvc),
		PO:     handler.NewPOHandler(poSvc),
	})
}
