package router

import (
	"github.com/gin-gonic/gin"

	"procurement/internal/auth"
	"procurement/internal/handler"
	mw "procurement/internal/middleware" // 起个短名字 mw，下面写 mw.Auth、mw.Require
)

// Handlers 收集所有 handler，main 组装好以后一次传进来。
type Handlers struct {
	Health   *handler.HealthHandler
	Auth     *handler.AuthHandler
	PR       *handler.PRHandler
	PO       *handler.POHandler
	Supplier *handler.SupplierHandler
	Material *handler.MaterialHandler
}

// New 是全部路由的唯一登记处：看这一个文件就知道有哪些接口、每个接口经过哪些中间件。
// idem 是幂等中间件（middleware.Idempotent），挂在"做两遍会出事"的写接口上。
func New(mode string, secret []byte, idem gin.HandlerFunc, h Handlers) *gin.Engine {
	gin.SetMode(mode)

	r := gin.New()
	// 不信任任何代理：c.ClientIP() 只看 TCP 连接的对端地址，不看客户端能随便伪造的 X-Forwarded-For。
	_ = r.SetTrustedProxies(nil)
	// 顺序有讲究：RequestID 最先（后面每一站都要用编号）；AccessLog 包在 Recovery 外面（panic 变成 500 后也记得到）
	r.Use(mw.RequestID(), mw.AccessLog(), mw.Recovery())

	r.GET("/healthz", h.Health.Check)

	api := r.Group("/api/v1")
	api.POST("/auth/login", h.Auth.Login) // 公开：还没有 token

	// 下面的接口都要先过 Auth（认人，失败 401），再按需过 Require（看权限点，失败 403）
	authed := api.Group("", mw.Auth(secret))
	authed.GET("/me", h.Auth.Me)

	// 采购申请和审批：路由上写权限点，不写角色
	authed.POST("/purchase-requests", mw.Require(auth.PermPRCreate), h.PR.Create)
	authed.GET("/purchase-requests", mw.Require(auth.PermPRRead), h.PR.List)
	authed.GET("/purchase-requests/:id", mw.Require(auth.PermPRRead), h.PR.Get)
	authed.POST("/purchase-requests/:id/submit", mw.Require(auth.PermPRCreate), h.PR.Submit)
	authed.POST("/purchase-requests/:id/approve", mw.Require(auth.PermPRApprove), h.PR.Approve)
	authed.POST("/purchase-requests/:id/reject", mw.Require(auth.PermPRApprove), h.PR.Reject)
	authed.GET("/approvals/todo", mw.Require(auth.PermPRApprove), h.PR.Todo)

	// 订单、收货、发票
	authed.POST("/purchase-orders", mw.Require(auth.PermPOWrite), idem, h.PO.Create)
	authed.GET("/purchase-orders/:id", mw.Require(auth.PermPORead), h.PO.Get)
	authed.POST("/purchase-orders/:id/receipts", mw.Require(auth.PermReceiptConfirm), idem, h.PO.Receive) // 幂等放在权限之后：没权限的请求不占幂等键
	authed.POST("/invoices", mw.Require(auth.PermPOWrite), h.PO.CreateInvoice)

	// 供应商（主数据）：查详情、修改
	authed.GET("/suppliers/:id", mw.Require(auth.PermSupplierRead), h.Supplier.Get)
	authed.PUT("/suppliers/:id", mw.Require(auth.PermSupplierWrite), h.Supplier.Update)

	// 物料（主数据）：按关键字搜、修改（4-9）
	authed.GET("/materials", mw.Require(auth.PermMaterialRead), h.Material.Search)
	authed.PUT("/materials/:id", mw.Require(auth.PermMaterialWrite), h.Material.Update)

	return r
}
