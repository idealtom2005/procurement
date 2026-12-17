package repository

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/model"
)

// ---------- 6-1 物料：列表、新建、停用、历史成交价 ----------

// Page 不带关键字时的物料列表（维护物料的页面要看到停用的），按 id 倒序分页。
func (r *MaterialRepository) Page(ctx context.Context, page, size int) ([]model.Material, int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&model.Material{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []model.Material{}
	err := r.db.WithContext(ctx).Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error
	return list, total, err
}

// Create 新建物料。tx 是调用方的事务（和本地消息表一起提交）。编码重复会撞 uk_code。
func (r *MaterialRepository) Create(ctx context.Context, tx *gorm.DB, m *model.Material) error {
	return tx.WithContext(ctx).Create(m).Error
}

// PricePoint 历史成交价的一条：哪张订单、哪家供应商、多少钱、什么时候。
type PricePoint struct {
	PONo         string          `json:"po_no,omitempty"`
	SupplierID   uint64          `json:"supplier_id,omitempty"`
	SupplierName string          `json:"supplier_name,omitempty"`
	UnitPrice    decimal.Decimal `json:"unit_price"`
	Quantity     uint32          `json:"quantity"`
	CreatedAt    time.Time       `json:"created_at"`
}

// PriceHistory 某个物料最近 limit 次的成交价：查 po_item（走 idx_material_created），只算已经下单的（不算待下单）。
func (r *MaterialRepository) PriceHistory(ctx context.Context, materialID uint64, limit int) ([]PricePoint, error) {
	list := []PricePoint{} // 不能写 var list []PricePoint：查不到时它是 nil，JSON 里是 null 不是 []，页面会一直转圈
	err := r.db.WithContext(ctx).Table("po_item pi").
		Select("po.po_no, po.supplier_id, s.name AS supplier_name, pi.unit_price, pi.quantity, pi.created_at").
		Joins("JOIN purchase_order po ON po.id = pi.po_id").
		Joins("LEFT JOIN supplier s ON s.id = po.supplier_id").
		Where("pi.material_id = ? AND po.status <> ? AND po.status <> ?", materialID, model.POPending, model.POCancelled).
		Order("pi.created_at DESC").Limit(limit).
		Scan(&list).Error
	return list, err
}
