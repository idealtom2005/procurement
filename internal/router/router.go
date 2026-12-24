package router

import (
	"github.com/gin-gonic/gin"

	"procurement/internal/auth"
	"procurement/internal/handler"
	mw "procurement/internal/middleware" // 起个短名字 mw，下面写 mw.Auth、mw.Require
)

// Handlers 收集所有 handler，main 组装好以后一次传进来。
type Handlers struct {
	Health    *handler.HealthHandler
	Auth      *handler.AuthHandler
	PR        *handler.PRHandler
	PO        *handler.POHandler
	Supplier  *handler.SupplierHandler
	Material  *handler.MaterialHandler
	User      *handler.UserHandler      // 6-1
	Dashboard *handler.DashboardHandler // 6-1
	Quote     *handler.QuoteHandler     // 6-1
	Assistant *handler.AssistantHandler // 6-2
	PriceScan *handler.PriceScanHandler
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

	r.GET("/livez", h.Health.Live)    // K8s 存活探针：不行就重启
	r.GET("/readyz", h.Health.Ready)  // K8s 就绪探针：不行就先不派请求
	r.GET("/healthz", h.Health.Ready) // Compose 的 healthcheck 在用

	api := r.Group("/api/v1")
	api.POST("/auth/login", h.Auth.Login) // 公开：还没有 token

	// 下面的接口都要先过 Auth（认人，失败 401），再按需过 Require（看权限点，失败 403）
	authed := api.Group("", mw.Auth(secret))
	authed.GET("/me", h.Auth.Me)

	// 用户管理、看板（6-1，管理员）
	authed.GET("/users", mw.Require(auth.PermUserManage), h.User.List)
	authed.POST("/users", mw.Require(auth.PermUserManage), h.User.Create)
	authed.PATCH("/users/:id", mw.Require(auth.PermUserManage), h.User.Update)
	authed.GET("/admin/dashboard", mw.Require(auth.PermDashboard), h.Dashboard.Get)

	// 采购申请和审批：路由上写权限点，不写角色
	authed.POST("/purchase-requests", mw.Require(auth.PermPRCreate), h.PR.Create)
	authed.GET("/purchase-requests", mw.Require(auth.PermPRRead), h.PR.List)
	authed.GET("/purchase-requests/:id", mw.Require(auth.PermPRRead), h.PR.Get)
	authed.PUT("/purchase-requests/:id", mw.Require(auth.PermPRCreate), h.PR.Update)         // 6-1
	authed.POST("/purchase-requests/:id/cancel", mw.Require(auth.PermPRCreate), h.PR.Cancel) // 6-1
	// 6-1：申请人按物料确认收货，后端分到各张订单
	authed.POST("/purchase-requests/:id/receipts", mw.Require(auth.PermReceiptConfirm), idem, h.PO.ReceiveByPR)
	authed.GET("/receipts/todo", mw.Require(auth.PermReceiptConfirm), h.PO.Receivable) // 6-1：待我收货（按物料）
	authed.POST("/purchase-requests/:id/submit", mw.Require(auth.PermPRCreate), h.PR.Submit)
	authed.POST("/purchase-requests/:id/approve", mw.Require(auth.PermPRApprove), h.PR.Approve)
	authed.POST("/purchase-requests/:id/reject", mw.Require(auth.PermPRApprove), h.PR.Reject)
	authed.GET("/approvals/todo", mw.Require(auth.PermPRApprove), h.PR.Todo)
	authed.GET("/approvals/done", mw.Require(auth.PermPRApprove), h.PR.Done)

	// 订单、收货、发票
	authed.POST("/purchase-orders", mw.Require(auth.PermPOWrite), idem, h.PO.Create)
	authed.GET("/purchase-orders", mw.Require(auth.PermPORead), h.PO.List) // 6-1
	authed.GET("/purchase-orders/:id", mw.Require(auth.PermPORead), h.PO.Get)
	authed.POST("/purchase-orders/:id/receipts", mw.Require(auth.PermReceiptConfirm), idem, h.PO.Receive) // 幂等放在权限之后：没权限的请求不占幂等键
	// 6-1：供应商发货、开发票（只能是发给自己家的订单）；财务看发票、重新匹配、放款
	authed.POST("/purchase-orders/:id/shipments", mw.Require(auth.PermSupplierOrder), idem, h.PO.Ship)
	authed.POST("/invoices", mw.Require(auth.PermSupplierOrder), h.PO.CreateInvoice)
	authed.GET("/invoices", mw.Require(auth.PermPORead), h.PO.ListInvoices)
	authed.GET("/invoices/:id", mw.Require(auth.PermPORead), h.PO.GetInvoice)
	authed.POST("/invoices/:id/rematch", mw.Require(auth.PermInvoicePay), h.PO.Rematch)
	authed.POST("/invoices/:id/pay", mw.Require(auth.PermInvoicePay), h.PO.Pay)

	// 供应商（主数据）：查详情、修改；6-1 加列表、引入、准入审核、停用
	authed.GET("/suppliers", mw.Require(auth.PermSupplierRead), h.Supplier.List)
	authed.GET("/suppliers/:id", mw.Require(auth.PermSupplierRead), h.Supplier.Get)
	authed.POST("/suppliers", mw.Require(auth.PermSupplierWrite), h.Supplier.Create)
	authed.PUT("/suppliers/:id", mw.Require(auth.PermSupplierWrite), h.Supplier.Update)
	authed.POST("/suppliers/:id/approve", mw.Require(auth.PermSupplierReview), h.Supplier.Approve)
	authed.POST("/suppliers/:id/reject", mw.Require(auth.PermSupplierReview), h.Supplier.Reject)
	authed.PATCH("/suppliers/:id/status", mw.Require(auth.PermSupplierReview), h.Supplier.SetStatus)

	// 物料（主数据）：按关键字搜、修改（4-9）；6-1 加详情、新建、启停、历史成交价
	authed.GET("/materials", mw.Require(auth.PermMaterialRead), h.Material.Search)
	authed.GET("/materials/:id", mw.Require(auth.PermMaterialRead), h.Material.Get)
	authed.GET("/materials/:id/price-history", mw.Require(auth.PermMaterialRead), h.Material.PriceHistory)
	authed.POST("/materials", mw.Require(auth.PermMaterialWrite), h.Material.Create)
	authed.PUT("/materials/:id", mw.Require(auth.PermMaterialWrite), h.Material.Update)
	authed.PATCH("/materials/:id/status", mw.Require(auth.PermMaterialWrite), h.Material.SetStatus)
	authed.GET("/materials/:id/quotes", mw.Require(auth.PermMaterialRead), h.Quote.ForMaterial) // 6-1：字段按角色给

	// 供应商报价（6-1，供应商账号）：只看、只改自己家的
	authed.GET("/supplier-quotes", mw.Require(auth.PermQuoteManage), h.Quote.MyList)
	authed.POST("/supplier-quotes", mw.Require(auth.PermQuoteManage), h.Quote.Save)
	authed.PATCH("/supplier-quotes/:id/status", mw.Require(auth.PermQuoteManage), h.Quote.SetStatus)

	// 异常成交价扫描（审批人、管理员）
	authed.POST("/price-scans", mw.Require(auth.PermPriceScan), h.PriceScan.Run)
	authed.GET("/price-scans/latest", mw.Require(auth.PermPriceScan), h.PriceScan.Latest)

	// 采购助手（6-2）：只要登录就能用；能查到什么，由工具按当前用户的权限决定
	authed.POST("/assistant/chat", h.Assistant.Chat)
	authed.GET("/assistant/models", h.Assistant.Models)               // 能选哪些模型
	authed.GET("/assistant/conversations", h.Assistant.Conversations) // 历史会话列表
	authed.GET("/assistant/conversations/:id", h.Assistant.History)   // 点开一段历史对话

	return r
}
