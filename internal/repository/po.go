package repository

import (
	"context"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/model"
)

// PORepository：订单、收货单、发票的读写。
type PORepository struct {
	db *gorm.DB
}

func NewPORepository(db *gorm.DB) *PORepository { return &PORepository{db: db} }

func (r *PORepository) WithTx(tx *gorm.DB) *PORepository { return &PORepository{db: tx} }

// CreatePO 插入订单头和明细（po.Items 一起插）。同一张申请第二次下单会撞 uk_pr_id。
func (r *PORepository) CreatePO(ctx context.Context, po *model.PurchaseOrder) error {
	return r.db.WithContext(ctx).Create(po).Error
}

// GetPO 查订单头加明细。
func (r *PORepository) GetPO(ctx context.Context, id uint64) (*model.PurchaseOrder, error) {
	var po model.PurchaseOrder
	err := r.db.WithContext(ctx).Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("id") }).First(&po, id).Error
	if err != nil {
		return nil, err
	}
	return &po, nil
}

// GetPOByPRID 按申请查订单（含明细）。一张申请最多一张订单（uk_pr_id）。
func (r *PORepository) GetPOByPRID(ctx context.Context, prID uint64) (*model.PurchaseOrder, error) {
	var po model.PurchaseOrder
	err := r.db.WithContext(ctx).Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("id") }).
		Where("pr_id = ?", prID).First(&po).Error
	if err != nil {
		return nil, err
	}
	return &po, nil
}

// ConfirmPending 待下单 → 待收货，填上供应商、采购员、总额。
// 条件更新 WHERE status = 待下单：两个人同时确认同一张，只有先到的改到 1 行。
func (r *PORepository) ConfirmPending(ctx context.Context, id uint64, cols map[string]any) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.PurchaseOrder{}).
		Where("id = ? AND status = ?", id, model.POPending).Updates(cols)
	return res.RowsAffected == 1, res.Error
}

// SetItemPrice 给订单行填成交单价和金额。
func (r *PORepository) SetItemPrice(ctx context.Context, itemID uint64, price, amount decimal.Decimal) error {
	return r.db.WithContext(ctx).Model(&model.POItem{}).Where("id = ?", itemID).
		Updates(map[string]any{"unit_price": price, "amount": amount}).Error
}

func (r *PORepository) UpdatePOStatus(ctx context.Context, id uint64, st model.POStatus) error {
	return r.db.WithContext(ctx).Model(&model.PurchaseOrder{}).Where("id = ?", id).Update("status", st).Error
}

// AddReceived 已收数量加上本次收的。用 gorm.Expr 让 MySQL 自己算 received_qty + ?，不是 Go 里算好再写回。
// 条件更新：WHERE 里带上 received_qty + ? <= quantity，"还能不能收"和"加上去"在同一条 UPDATE 里由 MySQL 判断。
// 两次收货同时提交时，后到的那条等前一个提交后按最新的 received_qty 判断，超了就改到 0 行，返回 false。
func (r *PORepository) AddReceived(ctx context.Context, poItemID uint64, qty uint32) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.POItem{}).
		Where("id = ? AND received_qty + ? <= quantity", poItemID, qty).
		Update("received_qty", gorm.Expr("received_qty + ?", qty))
	return res.RowsAffected == 1, res.Error
}

// AddInvoiced 匹配通过后，已开票数量加上发票数量。
func (r *PORepository) AddInvoiced(ctx context.Context, poItemID uint64, qty uint32) error {
	return r.db.WithContext(ctx).Model(&model.POItem{}).Where("id = ?", poItemID).
		Update("invoiced_qty", gorm.Expr("invoiced_qty + ?", qty)).Error
}

// CreateGR 插入收货单头和明细。
func (r *PORepository) CreateGR(ctx context.Context, gr *model.GoodsReceipt) error {
	return r.db.WithContext(ctx).Create(gr).Error
}

// CreateInvoice 插入发票头和明细。同一供应商的同一发票号第二次录入会撞 uk_supplier_invoice。
func (r *PORepository) CreateInvoice(ctx context.Context, inv *model.Invoice) error {
	return r.db.WithContext(ctx).Create(inv).Error
}

// SupplierRepository：按 id 查、改基本信息。
type SupplierRepository struct {
	db *gorm.DB
}

func NewSupplierRepository(db *gorm.DB) *SupplierRepository { return &SupplierRepository{db: db} }

func (r *SupplierRepository) Get(ctx context.Context, id uint64) (*model.Supplier, error) {
	var s model.Supplier
	if err := r.db.WithContext(ctx).First(&s, id).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// Update 改名称和联系人。返回改到的行数：0 行说明没有这家供应商。
func (r *SupplierRepository) Update(ctx context.Context, id uint64, name, contactName, contactPhone string) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.Supplier{}).Where("id = ?", id).
		Updates(map[string]any{"name": name, "contact_name": contactName, "contact_phone": contactPhone})
	return res.RowsAffected, res.Error
}
