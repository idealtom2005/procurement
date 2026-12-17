package repository

import (
	"context"

	"procurement/internal/model"
)

// ---------- 6-1 供应商：列表、引入、准入审核、停用 ----------

// List 分页，q 按名称模糊找，status 不为 0 时只要这个状态（管理员看待审核、采购员下单只列启用的，走 idx_status）。
func (r *SupplierRepository) List(ctx context.Context, q string, status int8, page, size int) ([]model.Supplier, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.Supplier{})
	if q != "" {
		db = db.Where("name LIKE ?", "%"+q+"%")
	}
	if status != 0 {
		db = db.Where("status = ?", status)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.Supplier
	if err := db.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	// 补上引入人、审核人的名字：收集 id，一条 IN 查询
	var ids []uint64
	for _, s := range list {
		ids = append(ids, s.CreatedBy)
		if s.ReviewedBy != nil {
			ids = append(ids, *s.ReviewedBy)
		}
	}
	names, err := Names(ctx, r.db, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range list {
		list[i].CreatedByName = names[list[i].CreatedBy]
		if id := list[i].ReviewedBy; id != nil {
			list[i].ReviewedByName = names[*id]
		}
	}
	return list, total, nil
}

// Create 引入一家供应商（状态由 service 定成"待审核"）。编码重复会撞 uk_code。
func (r *SupplierRepository) Create(ctx context.Context, s *model.Supplier) error {
	return r.db.WithContext(ctx).Create(s).Error
}

// UpdateIfStatus 条件更新：只有当前状态是 from 才改。返回是否改到：两个管理员同时审，只有一个成功。
func (r *SupplierRepository) UpdateIfStatus(ctx context.Context, id uint64, from int8, cols map[string]any) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.Supplier{}).Where("id = ? AND status = ?", id, from).Updates(cols)
	return res.RowsAffected == 1, res.Error
}
