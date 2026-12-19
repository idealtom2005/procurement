package auth

import (
	"slices"

	"procurement/internal/model"
)

// 权限点（design.md 2.2）。路由上写需要哪个权限点，不写需要哪个角色。
const (
	PermPRRead         = "pr:read"
	PermPRCreate       = "pr:create"
	PermPRApprove      = "pr:approve"
	PermPORead         = "po:read"
	PermPOWrite        = "po:write"
	PermReceiptConfirm = "receipt:confirm"
	PermSupplierRead   = "supplier:read"
	PermSupplierWrite  = "supplier:create" // design.md 2.2：引入、修改供应商
	PermMaterialRead   = "material:read"   // 4-9：搜物料，所有人都要用（申请人填申请时选物料）
	PermMaterialWrite  = "material:write"  // 4-9：维护物料（design.md 2.2：采购员、管理员）
	PermSupplierReview = "supplier:review" // 6-1：审核供应商准入、停用（管理员）
	PermUserManage     = "user:manage"     // 6-1：管用户（管理员）
	PermDashboard      = "dashboard:read"  // 6-1：管理员看板（只读汇总）
	PermQuoteManage    = "quote:manage"    // 6-1：供应商维护自己的报价
	PermSupplierOrder  = "supplier:order"  // 6-1：供应商看发给自己的订单、发货、开发票
	PermInvoicePay     = "invoice:pay"     // 6-1：财务放款、重新匹配
	PermPriceScan      = "price:scan"      // 扫描异常成交价、看扫描结果（审批人、管理员）
)

// rolePerms 是"角色 → 权限点"的唯一一张表，调权限只改这里。
var rolePerms = map[model.Role][]string{
	model.RoleRequester: {PermPRRead, PermPRCreate, PermPORead, PermReceiptConfirm, PermSupplierRead, PermMaterialRead},
	model.RoleApprover:  {PermPRRead, PermPRApprove, PermSupplierRead, PermMaterialRead, PermPriceScan},
	model.RoleBuyer:     {PermPRRead, PermPORead, PermPOWrite, PermSupplierRead, PermSupplierWrite, PermMaterialRead, PermMaterialWrite},
	// 财务：看全部订单、发票、收货单和三单匹配结果，放款（和管理员分开：管理员能建供应商账号，不能再让他放款）
	model.RoleFinance: {PermPRRead, PermPORead, PermSupplierRead, PermMaterialRead, PermInvoicePay},
	// 管理员：单据只读，不能审批、不能下单（职责分离）；管用户、审核供应商准入、维护物料、看板
	model.RoleAdmin: {PermPRRead, PermPORead, PermSupplierRead, PermMaterialRead, PermMaterialWrite,
		PermSupplierReview, PermUserManage, PermDashboard, PermPriceScan},
	// 供应商账号：只能搜物料、维护自己的报价；看不到别家报价、供应商列表和公司单据
	// 订单、发票只能看到发给自己家的（数据权限在 service 里按 supplier_id 过滤）
	model.RoleSupplier: {PermMaterialRead, PermQuoteManage, PermPORead, PermSupplierOrder},
}

// Has 判断某个角色有没有某个权限点。
func Has(role model.Role, perm string) bool {
	return slices.Contains(rolePerms[role], perm)
}

// Perms 返回角色的全部权限点，给 GET /me 用（前端据此决定显示哪些按钮）。
func Perms(role model.Role) []string {
	return rolePerms[role]
}

// SeesSuppliers 能不能看到"哪家供应商报了多少、成交给了谁"：采购员比价下单、管理员审计要看；
// 申请人、审批人只看均价（6-1：申请时看不到供应商信息）。
// 例外：审批人在异常成交价扫描的结果里看得到供应商，不然不知道是谁涨的价（PermPriceScan 单独控制，不走这里）。
func SeesSuppliers(role model.Role) bool {
	return role == model.RoleBuyer || role == model.RoleAdmin || role == model.RoleFinance
}
