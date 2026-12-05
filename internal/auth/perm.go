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
	PermMaterialWrite  = "material:write"  // 4-9：维护物料，只有采购员（design.md 2.2）
)

// rolePerms 是"角色 → 权限点"的唯一一张表，调权限只改这里。
// 骨架只放用到的权限点；供应商、物料、用户管理的权限点到阶段四做那些接口时再加。
var rolePerms = map[model.Role][]string{
	model.RoleRequester: {PermPRRead, PermPRCreate, PermPORead, PermReceiptConfirm, PermSupplierRead, PermMaterialRead},
	model.RoleApprover:  {PermPRRead, PermPRApprove, PermSupplierRead, PermMaterialRead},
	model.RoleBuyer:     {PermPRRead, PermPORead, PermPOWrite, PermSupplierRead, PermSupplierWrite, PermMaterialRead, PermMaterialWrite},
	model.RoleAdmin:     {PermPRRead, PermPORead, PermSupplierRead, PermMaterialRead}, // 管理员只读，不能审批、不能下单（职责分离）
}

// Has 判断某个角色有没有某个权限点。
func Has(role model.Role, perm string) bool {
	return slices.Contains(rolePerms[role], perm)
}

// Perms 返回角色的全部权限点，给 GET /me 用（前端据此决定显示哪些按钮）。
func Perms(role model.Role) []string {
	return rolePerms[role]
}
