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

// GetPendingByPRID 按申请查待下单（含明细）。一张申请最多一张待下单（uk_pr_supplier，待下单的 supplier_id = 0）。
func (r *PORepository) GetPendingByPRID(ctx context.Context, prID uint64) (*model.PurchaseOrder, error) {
	var po model.PurchaseOrder
	err := r.db.WithContext(ctx).Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("id") }).
		Where("pr_id = ? AND status = ?", prID, model.POPending).First(&po).Error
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

// SetItemPrice 给订单行填成交单价、金额、没选最低价的理由。
func (r *PORepository) SetItemPrice(ctx context.Context, itemID uint64, price, amount decimal.Decimal, reason string) error {
	return r.db.WithContext(ctx).Model(&model.POItem{}).Where("id = ?", itemID).
		Updates(map[string]any{"unit_price": price, "amount": amount, "price_reason": reason}).Error
}

// DeleteItems 删掉订单行（6-1：待下单拆单时，别家供应商的物料移到新订单）。
func (r *PORepository) DeleteItems(ctx context.Context, ids []uint64) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&model.POItem{}).Error
}

// ListByPR 一张申请的所有已下单的订单（不含待下单），带明细。申请人按物料收货时用。
func (r *PORepository) ListByPR(ctx context.Context, prID uint64) ([]model.PurchaseOrder, error) {
	var list []model.PurchaseOrder
	err := r.db.WithContext(ctx).Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("id") }).
		Where("pr_id = ? AND status <> ?", prID, model.POPending).Order("id").Find(&list).Error
	return list, err
}

func (r *PORepository) UpdatePOStatus(ctx context.Context, id uint64, st model.POStatus) error {
	return r.db.WithContext(ctx).Model(&model.PurchaseOrder{}).Where("id = ?", id).Update("status", st).Error
}

// AddReceived 已收数量加上本次收的。用 gorm.Expr 让 MySQL 自己算 received_qty + ?，不是 Go 里算好再写回。
// 条件更新：WHERE 里带上 received_qty + ? <= shipped_qty（6-1 起：收货不能超过已发货），"还能不能收"和"加上去"在同一条 UPDATE 里由 MySQL 判断。
// 两次收货同时提交时，后到的那条等前一个提交后按最新的 received_qty 判断，超了就改到 0 行，返回 false。
func (r *PORepository) AddReceived(ctx context.Context, poItemID uint64, qty uint32) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.POItem{}).
		Where("id = ? AND received_qty + ? <= shipped_qty", poItemID, qty).
		Update("received_qty", gorm.Expr("received_qty + ?", qty))
	return res.RowsAffected == 1, res.Error
}

// AddShipped 已发数量加上本次发的（6-1），条件更新：发货总数不能超过订购数量，做法和 AddReceived 一样。
func (r *PORepository) AddShipped(ctx context.Context, poItemID uint64, qty uint32) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.POItem{}).
		Where("id = ? AND shipped_qty + ? <= quantity", poItemID, qty).
		Update("shipped_qty", gorm.Expr("shipped_qty + ?", qty))
	return res.RowsAffected == 1, res.Error
}

// CreateShipment 插入发货单头和明细。
func (r *PORepository) CreateShipment(ctx context.Context, sh *model.Shipment) error {
	return r.db.WithContext(ctx).Create(sh).Error
}

// InvoiceFilter 发票列表的条件（6-1）：数据权限（供应商只看自己的、申请人只看自己申请的）和状态筛选。
type InvoiceFilter struct {
	SupplierID  uint64 // 不为 0：只看这家供应商的
	RequesterID uint64 // 不为 0：只看这个人申请的订单的
	MatchStatus int8   // 不为 0：只看这个匹配状态
	PayStatus   *int8  // 不为 nil：只看这个付款状态
}

// InvoiceRow 发票列表的一行：发票头 + 订单号、供应商名。
type InvoiceRow struct {
	model.Invoice
	PONo         string `json:"po_no" gorm:"column:po_no"`
	SupplierName string `json:"supplier_name"`
}

// ListInvoices 发票列表，按 id 倒序。财务的"应付"= 匹配通过、未付款（走 idx_match_pay）。
func (r *PORepository) ListInvoices(ctx context.Context, f InvoiceFilter, page, size int) ([]InvoiceRow, int64, error) {
	db := r.db.WithContext(ctx).Table("invoice").
		Joins("JOIN purchase_order po ON po.id = invoice.po_id").
		Joins("LEFT JOIN supplier s ON s.id = invoice.supplier_id")
	if f.SupplierID != 0 {
		db = db.Where("invoice.supplier_id = ?", f.SupplierID)
	}
	if f.RequesterID != 0 {
		db = db.Joins("JOIN purchase_request pr ON pr.id = po.pr_id").Where("pr.requester_id = ?", f.RequesterID)
	}
	if f.MatchStatus != 0 {
		db = db.Where("invoice.match_status = ?", f.MatchStatus)
	}
	if f.PayStatus != nil {
		db = db.Where("invoice.pay_status = ?", *f.PayStatus)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []InvoiceRow{}
	err := db.Select("invoice.*, po.po_no, s.name AS supplier_name").
		Order("invoice.id DESC").Offset((page - 1) * size).Limit(size).Scan(&list).Error
	return list, total, err
}

// Pay 放款：条件更新，只有"匹配通过、未付款"的才改，两次点放款只有一次成功。
func (r *PORepository) Pay(ctx context.Context, invoiceID, by uint64, at any) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.Invoice{}).
		Where("id = ? AND match_status = ? AND pay_status = ?", invoiceID, model.MatchPassed, model.Unpaid).
		Updates(map[string]any{"pay_status": model.Paid, "paid_at": at, "paid_by": by})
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

// ---------- 6-1 订单列表、订单详情带收货和发票、发票详情 ----------

// 供应商订单列表的待办筛选
const (
	TodoShip    = "ship"
	TodoInvoice = "invoice"
)

// ListPO 订单列表，按创建时间倒序。requesterID 不为 0 时只要这个人申请的（数据权限：申请人只看自己的）；
// supplierID 不为 0 时只要发给这家的（6-1：供应商只看自己的）；
// status 为 nil 时不按状态过滤（待下单的状态是 0，所以用指针区分"没传"和"传了 0"）；
// todo 是供应商的待办：ship = 还有物料没发完，invoice = 有收了货还没开票的，空 = 不过滤。
func (r *PORepository) ListPO(ctx context.Context, requesterID, supplierID uint64, status *model.POStatus, todo string, page, size int) ([]model.PurchaseOrder, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.PurchaseOrder{})
	if requesterID != 0 {
		db = db.Joins("JOIN purchase_request pr ON pr.id = purchase_order.pr_id").Where("pr.requester_id = ?", requesterID)
	}
	if supplierID != 0 {
		db = db.Where("purchase_order.supplier_id = ?", supplierID)
	}
	if status != nil {
		db = db.Where("purchase_order.status = ?", *status)
	}
	switch todo {
	case TodoShip:
		db = db.Where("purchase_order.status IN ? AND EXISTS (SELECT 1 FROM po_item i WHERE i.po_id = purchase_order.id AND i.shipped_qty < i.quantity)",
			[]model.POStatus{model.POWaiting, model.POPartial, model.POReceived})
	case TodoInvoice:
		db = db.Where("EXISTS (SELECT 1 FROM po_item i WHERE i.po_id = purchase_order.id AND i.invoiced_qty < i.received_qty)")
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []model.PurchaseOrder{}
	err := db.Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("id") }).Order("purchase_order.id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error
	return list, total, err
}

// GetPOFull 订单详情：头、明细、收货单（带明细）、发票（带明细）。
func (r *PORepository) GetPOFull(ctx context.Context, id uint64) (*model.PurchaseOrder, error) {
	var po model.PurchaseOrder
	err := r.db.WithContext(ctx).
		Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("id") }).
		Preload("Shipments.Items").Preload("Receipts.Items").Preload("Invoices.Items").
		First(&po, id).Error
	if err != nil {
		return nil, err
	}
	return &po, nil
}

// GetInvoice 发票头加明细。
func (r *PORepository) GetInvoice(ctx context.Context, id uint64) (*model.Invoice, error) {
	var inv model.Invoice
	if err := r.db.WithContext(ctx).Preload("Items").First(&inv, id).Error; err != nil {
		return nil, err
	}
	return &inv, nil
}

// UpdateInvoiceIfStatus 条件更新发票匹配结果：只有当前还是 from 才改，两次重新匹配同时来只有一个成功。
func (r *PORepository) UpdateInvoiceIfStatus(ctx context.Context, id uint64, from model.MatchStatus, cols map[string]any) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.Invoice{}).Where("id = ? AND match_status = ?", id, from).Updates(cols)
	return res.RowsAffected == 1, res.Error
}

// ReceivableRow 申请人"待我收货"的一行：哪张申请的哪个物料，订了多少、供应商发了多少、收了多少（6-1）。
type ReceivableRow struct {
	PRID         uint64 `json:"pr_id" gorm:"column:pr_id"`
	PRNo         string `json:"pr_no" gorm:"column:pr_no"`
	Title        string `json:"title"`
	MaterialID   uint64 `json:"material_id"`
	MaterialName string `json:"material_name"`
	Spec         string `json:"spec"`
	Unit         string `json:"unit"`
	Quantity     uint32 `json:"quantity"`
	ShippedQty   uint32 `json:"shipped_qty"`
	ReceivedQty  uint32 `json:"received_qty"`
}

// ListReceivable 某个申请人还没收完的物料（已下单、已收 < 订购），分页。
// 现在就能收的（已发 > 已收）排在前面，其余等供应商发货；同一类里按申请从新到旧。
// 一个物料只在一张订单里，所以按订单行列出来就是按物料列出来；申请人不用知道拆成了几张订单。
func (r *PORepository) ListReceivable(ctx context.Context, requesterID uint64, page, size int) ([]ReceivableRow, int64, error) {
	db := r.db.WithContext(ctx).Table("po_item pi").
		Joins("JOIN purchase_order po ON po.id = pi.po_id").
		Joins("JOIN purchase_request pr ON pr.id = po.pr_id").
		Where("pr.requester_id = ? AND po.status IN ? AND pi.received_qty < pi.quantity",
			requesterID, []model.POStatus{model.POWaiting, model.POPartial})
	var total int64
	// Session：后面 Count 和 Scan 各用一份，Count 改过的 SELECT 不会带到 Scan 里
	db = db.Session(&gorm.Session{})
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []ReceivableRow{}
	err := db.Select("pr.id AS pr_id, pr.pr_no, pr.title, pi.material_id, pi.material_name, pi.spec, pi.unit, pi.quantity, pi.shipped_qty, pi.received_qty").
		Order("pi.shipped_qty > pi.received_qty DESC, pr.id DESC, pi.id").Offset((page - 1) * size).Limit(size).
		Scan(&list).Error
	return list, total, err
}
