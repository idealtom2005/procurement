package repository

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"procurement/internal/model"
)

// QuoteRepository 供应商报价（6-1）。
type QuoteRepository struct {
	db *gorm.DB
}

func NewQuoteRepository(db *gorm.DB) *QuoteRepository { return &QuoteRepository{db: db} }

func (r *QuoteRepository) WithTx(tx *gorm.DB) *QuoteRepository { return &QuoteRepository{db: tx} }

// ListBySupplier 某家供应商自己的报价（走 uk_supplier_material 的最左列），带物料名称。
func (r *QuoteRepository) ListBySupplier(ctx context.Context, supplierID uint64, page, size int) ([]model.Quote, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.Quote{}).Where("supplier_id = ?", supplierID)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []model.Quote{}
	if err := db.Order("updated_at DESC, id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error; err != nil {
		return nil, 0, err
	}
	ids := make([]uint64, 0, len(list))
	for _, q := range list {
		ids = append(ids, q.MaterialID)
	}
	if len(ids) > 0 {
		var mats []model.Material
		if err := r.db.WithContext(ctx).Select("id, name, spec, unit").Where("id IN ?", ids).Find(&mats).Error; err != nil {
			return nil, 0, err
		}
		m := map[uint64]model.Material{}
		for _, x := range mats {
			m[x.ID] = x
		}
		for i := range list {
			mt := m[list[i].MaterialID]
			list[i].MaterialName, list[i].MaterialSpec, list[i].MaterialUnit = mt.Name, mt.Spec, mt.Unit
		}
	}
	return list, total, nil
}

// Upsert 报价：没有就插入，有了就改价并重新上架（INSERT ... ON DUPLICATE KEY UPDATE，靠 uk_supplier_material）。
func (r *QuoteRepository) Upsert(ctx context.Context, supplierID, materialID uint64, price decimal.Decimal) error {
	q := model.Quote{SupplierID: supplierID, MaterialID: materialID, Price: price, Status: model.QuoteActive}
	// updated_at 要自己写：不写的话由 MySQL 的 ON UPDATE CURRENT_TIMESTAMP 填，MySQL 容器是 UTC 时间，
	// 比程序写的北京时间早 8 小时，"按更新时间倒序"时刚改的价反而排到最后
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		DoUpdates: clause.Assignments(map[string]any{"price": price, "status": model.QuoteActive, "updated_at": time.Now()}),
	}).Create(&q).Error
}

// SetStatus 上架、下架。条件里带 supplier_id：只能改自己家的报价（别家的 id 改到 0 行）。
func (r *QuoteRepository) SetStatus(ctx context.Context, id, supplierID uint64, status int8) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.Quote{}).Where("id = ? AND supplier_id = ?", id, supplierID).Update("status", status)
	return res.RowsAffected == 1, res.Error
}

// ActiveFor 这些物料的所有有效报价：报价有效、而且供应商是启用的（停用、待审核的供应商报价不算）。
// 走 idx_material_status。按价格从低到高。
func (r *QuoteRepository) ActiveFor(ctx context.Context, materialIDs []uint64) ([]model.Quote, error) {
	list := []model.Quote{}
	if len(materialIDs) == 0 {
		return list, nil
	}
	// 先扫进临时结构体：model.Quote 的 SupplierName 标了 gorm:"-"（不是表里的列），Scan 会跳过它，联表查出来的名字装不进去
	var rows []struct {
		model.Quote
		SName string `gorm:"column:supplier_name"`
	}
	err := r.db.WithContext(ctx).Table("supplier_quote q").
		Select("q.id, q.supplier_id, q.material_id, q.price, q.status, q.updated_at, s.name AS supplier_name").
		Joins("JOIN supplier s ON s.id = q.supplier_id AND s.status = ?", model.SupplierActive).
		Where("q.material_id IN ? AND q.status = ?", materialIDs, model.QuoteActive).
		Order("q.material_id, q.price, q.supplier_id").
		Scan(&rows).Error
	for _, x := range rows {
		x.Quote.SupplierName = x.SName
		list = append(list, x.Quote)
	}
	return list, err
}

// HistMin 某个物料历史最低成交价（已经下单的订单，不算待下单、已取消）；没成交过返回 nil。
func (r *QuoteRepository) HistMin(ctx context.Context, materialID uint64) (*decimal.Decimal, error) {
	var v decimal.NullDecimal
	err := r.db.WithContext(ctx).Table("po_item pi").
		Joins("JOIN purchase_order po ON po.id = pi.po_id").
		Where("pi.material_id = ? AND po.status <> ? AND po.status <> ?", materialID, model.POPending, model.POCancelled).
		Select("MIN(pi.unit_price)").Scan(&v).Error
	if err != nil || !v.Valid {
		return nil, err
	}
	return &v.Decimal, nil
}
