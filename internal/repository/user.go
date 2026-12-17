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

// ---------- 6-1 用户管理 ----------

// Page 用户列表（管理员），按 id 分页，q 按用户名或姓名模糊找。
func (r *UserRepository) Page(ctx context.Context, q string, page, size int) ([]model.User, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.User{})
	if q != "" {
		like := "%" + q + "%"
		db = db.Where("username LIKE ? OR real_name LIKE ?", like, like)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []model.User{}
	if err := db.Order("id").Offset((page - 1) * size).Limit(size).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	// 6-1：供应商账号显示属于哪家
	var sids []uint64
	for _, u := range list {
		if u.SupplierID != nil {
			sids = append(sids, *u.SupplierID)
		}
	}
	if len(sids) > 0 {
		var sups []model.Supplier
		if err := r.db.WithContext(ctx).Select("id, name").Where("id IN ?", sids).Find(&sups).Error; err != nil {
			return nil, 0, err
		}
		names := map[uint64]string{}
		for _, x := range sups {
			names[x.ID] = x.Name
		}
		for i := range list {
			if id := list[i].SupplierID; id != nil {
				list[i].SupplierName = names[*id]
			}
		}
	}
	return list, total, nil
}

// Create 新建用户。用户名重复会撞 uk_username。
func (r *UserRepository) Create(ctx context.Context, u *model.User) error {
	return r.db.WithContext(ctx).Create(u).Error
}

// Update 改几列，返回改到的行数。
func (r *UserRepository) Update(ctx context.Context, id uint64, cols map[string]any) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).Updates(cols)
	return res.RowsAffected, res.Error
}

// Names 按 id 一次查出姓名（id → 姓名），列表页显示"申请人：张三"用，不用每行查一次。
func Names(ctx context.Context, db *gorm.DB, ids []uint64) (map[uint64]string, error) {
	m := map[uint64]string{}
	if len(ids) == 0 {
		return m, nil
	}
	var rows []struct {
		ID       uint64
		RealName string
	}
	if err := db.WithContext(ctx).Table("user").Select("id, real_name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, x := range rows {
		m[x.ID] = x.RealName
	}
	return m, nil
}
