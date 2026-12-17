package model

import "time"

// Role 是"有名字的 string 类型"：底层还是字符串，但和普通 string 不能混用，
// 函数参数写 Role，传一个随手拼的字符串就编译不过（常量除外，见笔记的语法部分）。
type Role string

const (
	RoleRequester Role = "requester" // 申请人
	RoleApprover  Role = "approver"  // 审批人
	RoleBuyer     Role = "buyer"     // 采购员
	RoleAdmin     Role = "admin"     // 管理员
	RoleSupplier  Role = "supplier"  // 6-1：供应商账号：报价、发货、开票、看收款
	RoleFinance   Role = "finance"   // 6-1：财务：看发票和三单匹配结果、放款
)

// Valid 判断是不是四个角色之一。新建用户、改角色时用它校验输入。
func (r Role) Valid() bool {
	switch r {
	case RoleRequester, RoleApprover, RoleBuyer, RoleAdmin, RoleSupplier, RoleFinance:
		return true
	}
	return false
}

// UserStatus 对应 user.status（TINYINT）
type UserStatus int8

const (
	UserActive   UserStatus = 1 // 启用
	UserDisabled UserStatus = 2 // 停用
)

// User 对应表 user。字段名按 GORM 的规则自动转成蛇形列名：
// ApprovalLevel → approval_level，PasswordHash → password_hash，所以不用逐个写 column 标签。
// 不嵌入 gorm.Model：它带 DeletedAt（软删除），我们的表没有这一列。
type User struct {
	ID            uint64     `json:"id"`
	Username      string     `json:"username"`
	PasswordHash  string     `json:"-"` // 永远不进 JSON，哪天误把 User 直接返回给前端也不会泄露
	RealName      string     `json:"real_name"`
	Role          Role       `json:"role"`
	ApprovalLevel int8       `json:"approval_level"`
	SupplierID    *uint64    `json:"supplier_id"`                      // 6-1：供应商账号属于哪家，其他角色是 nil（NULL）
	SupplierName  string     `json:"supplier_name,omitempty" gorm:"-"` // 页面显示用
	Status        UserStatus `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}
