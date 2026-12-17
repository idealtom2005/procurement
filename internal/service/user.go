package service

import (
	"context"

	"golang.org/x/crypto/bcrypt"

	"procurement/internal/apperr"
	"procurement/internal/model"
	"procurement/internal/repository"
)

// UserService 用户管理（6-1，管理员）：列表、新建、改角色和审批级别、启用停用。
type UserService struct {
	users *repository.UserRepository
}

func NewUserService(users *repository.UserRepository) *UserService { return &UserService{users: users} }

func (s *UserService) List(ctx context.Context, q string, page, size int) ([]model.User, int64, error) {
	return s.users.Page(ctx, q, page, size)
}

// checkLevel 审批人的级别只能是 1～3，其他角色必须是 0；供应商账号必须绑定一家供应商。
func checkLevel(role model.Role, level int8, supplierID *uint64) error {
	if !role.Valid() {
		return apperr.BadRequest("角色只能是 requester / approver / buyer / admin / supplier")
	}
	if (role == model.RoleSupplier) != (supplierID != nil && *supplierID != 0) {
		return apperr.BadRequest("供应商账号必须选一家供应商，其他角色不能选")
	}
	if role == model.RoleApprover && (level < 1 || level > 3) {
		return apperr.BadRequest("审批人的级别只能是 1、2、3")
	}
	if role != model.RoleApprover && level != 0 {
		return apperr.BadRequest("只有审批人有审批级别")
	}
	return nil
}

type CreateUserInput struct {
	Username, Password, RealName string
	Role                         model.Role
	ApprovalLevel                int8
	SupplierID                   *uint64 // 6-1：供应商账号属于哪家
}

// Create 新建用户：密码存 bcrypt 哈希，不存明文。
func (s *UserService) Create(ctx context.Context, in CreateUserInput) (*model.User, error) {
	if err := checkLevel(in.Role, in.ApprovalLevel, in.SupplierID); err != nil {
		return nil, err
	}
	if len(in.Password) < 8 {
		return nil, apperr.BadRequest("密码至少 8 位")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	u := &model.User{Username: in.Username, PasswordHash: string(hash), RealName: in.RealName,
		Role: in.Role, ApprovalLevel: in.ApprovalLevel, SupplierID: in.SupplierID, Status: model.UserActive}
	if err := s.users.Create(ctx, u); err != nil {
		if isDuplicate(err) {
			return nil, apperr.Conflict("用户名已存在")
		}
		return nil, err
	}
	return u, nil
}

// UpdateUserInput 指针字段：nil 表示不改这一项。
type UpdateUserInput struct {
	SupplierID    *uint64 // 改成供应商账号时要传
	Role          *model.Role
	ApprovalLevel *int8
	Status        *model.UserStatus
}

// Update 改角色、审批级别、启用停用。管理员不能改自己（免得把自己停用或降级后没人能管）。
// 注意：已经发出去的 token 里还是旧角色，要等它过期（2 小时）才生效。
func (s *UserService) Update(ctx context.Context, by Caller, id uint64, in UpdateUserInput) error {
	if id == by.ID {
		return apperr.Forbidden("不能修改自己的账号")
	}
	u, err := s.users.GetByID(ctx, id)
	if err != nil {
		return apperr.NotFound("用户不存在")
	}
	role, level, sup := u.Role, u.ApprovalLevel, u.SupplierID
	if in.Role != nil {
		role = *in.Role
		if role != model.RoleApprover {
			level = 0 // 不再是审批人，级别清零
		}
		if role != model.RoleSupplier {
			sup = nil // 不再是供应商账号，解绑
		}
	}
	if in.ApprovalLevel != nil {
		level = *in.ApprovalLevel
	}
	if in.SupplierID != nil {
		sup = in.SupplierID
	}
	if err := checkLevel(role, level, sup); err != nil {
		return err
	}
	cols := map[string]any{"role": role, "approval_level": level, "supplier_id": sup}
	if in.Status != nil {
		if *in.Status != model.UserActive && *in.Status != model.UserDisabled {
			return apperr.BadRequest("status 只能是 1（启用）或 2（停用）")
		}
		cols["status"] = *in.Status
	}
	_, err = s.users.Update(ctx, id, cols)
	return err
}
