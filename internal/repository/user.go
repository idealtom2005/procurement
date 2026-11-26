package repository

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"procurement/internal/model"
)

type UserRepository struct {
	db *gorm.DB
}

func NewUserRepository(db *gorm.DB) *UserRepository {
	return &UserRepository{db: db}
}

// 每个方法第一个参数都是 ctx，并用 WithContext 交给 GORM：
// 1. 客户端断开或超时，ctx 被取消，正在跑的 SQL 也会被取消；
// 2. 模块 2 会把 request_id 放进 ctx，SQL 日志就能带上它。

// UpsertByUsername：用户名不存在就插入，存在就更新这些列。只给 seed 用。
// 生成的 SQL 是 INSERT ... ON DUPLICATE KEY UPDATE，靠的是 uk_username 唯一索引。
func (r *UserRepository) UpsertByUsername(ctx context.Context, u *model.User) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "username"}}, // MySQL 不用这个，任何唯一键冲突都会走 UPDATE；PostgreSQL 才需要指明
		DoUpdates: clause.AssignmentColumns([]string{"password_hash", "real_name", "role", "approval_level", "status"}),
	}).Create(u).Error
}

// List 按 id 返回全部用户。用户只有几十个，先不分页（模块 5 的用户列表接口再加）。
func (r *UserRepository) List(ctx context.Context) ([]model.User, error) {
	var users []model.User
	err := r.db.WithContext(ctx).Order("id").Find(&users).Error
	return users, err
}

// GetByUsername 登录时用，走唯一索引 uk_username。查不到返回 gorm.ErrRecordNotFound。
func (r *UserRepository) GetByUsername(ctx context.Context, username string) (*model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).Where("username = ?", username).First(&u).Error
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// GetByID 给 GET /me 用。
func (r *UserRepository) GetByID(ctx context.Context, id uint64) (*model.User, error) {
	var u model.User
	if err := r.db.WithContext(ctx).First(&u, id).Error; err != nil {
		return nil, err
	}
	return &u, nil
}
