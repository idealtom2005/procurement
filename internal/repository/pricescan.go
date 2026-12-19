package repository

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/model"
)

// PriceScanRepository 异常成交价扫描：读成交、存结果、读最近一次结果。
type PriceScanRepository struct {
	db *gorm.DB
}

func NewPriceScanRepository(db *gorm.DB) *PriceScanRepository { return &PriceScanRepository{db: db} }

// Deal 一笔成交：订单里的一行。
type Deal struct {
	ItemID       uint64          `json:"po_item_id"`
	SupplierID   uint64          `json:"supplier_id"`
	BuyerID      uint64          `json:"buyer_id"`
	BuyerName    string          `json:"buyer_name"`
	MaterialID   uint64          `json:"material_id"`
	MaterialName string          `json:"material_name"`
	Spec         string          `json:"spec"`
	Unit         string          `json:"unit"`
	SupplierName string          `json:"supplier_name"`
	UnitPrice    decimal.Decimal `json:"unit_price"`
	Quantity     uint32          `json:"quantity"`
	PriceReason  string          `json:"price_reason"` // 采购员写的"没选最低价的理由"
	CreatedAt    time.Time       `json:"created_at"`
}

// Deals since 到 until 之间的成交，从旧到新。只算已经下单的（不算待下单、已取消）。materialIDs 为空就是全部物料。
func (r *PriceScanRepository) Deals(ctx context.Context, since, until time.Time, materialIDs []uint64) ([]Deal, error) {
	list := []Deal{}
	q := r.db.WithContext(ctx).Table("po_item pi").
		Select(`pi.id AS item_id, pi.material_id, pi.material_name, pi.spec, pi.unit, COALESCE(s.name, '') AS supplier_name,
			po.supplier_id, po.buyer_id, COALESCE(u.real_name, '') AS buyer_name, pi.unit_price, pi.quantity, pi.price_reason, pi.created_at`).
		Joins("JOIN purchase_order po ON po.id = pi.po_id").
		Joins("LEFT JOIN supplier s ON s.id = po.supplier_id").
		Joins("LEFT JOIN user u ON u.id = po.buyer_id").
		Where("pi.created_at BETWEEN ? AND ? AND po.status NOT IN ?", since, until, []model.POStatus{model.POPending, model.POCancelled})
	if len(materialIDs) > 0 {
		q = q.Where("pi.material_id IN ?", materialIDs)
	}
	err := q.Order("pi.created_at, pi.id").Scan(&list).Error
	return list, err
}

// Save 存一次扫描和它的全部结果。GORM 的 Create 会把 Anomalies 一起插入，在同一个事务里。
func (r *PriceScanRepository) Save(ctx context.Context, s *model.PriceScan) error {
	return r.db.WithContext(ctx).Create(s).Error
}

// Latest 最近一次扫描；一次都没扫过返回 nil。
func (r *PriceScanRepository) Latest(ctx context.Context) (*model.PriceScan, error) {
	var s model.PriceScan
	err := r.db.WithContext(ctx).Order("id DESC").First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &s, err
}

// AnomalyRow 页面上的一行：判断结果，加上那笔成交本身。
type AnomalyRow struct {
	model.PriceAnomaly
	POID         uint64          `json:"po_id" gorm:"column:po_id"`
	PONo         string          `json:"po_no" gorm:"column:po_no"`
	BuyerName    string          `json:"buyer_name"`
	MaterialID   uint64          `json:"material_id"`
	MaterialName string          `json:"material_name"`
	Spec         string          `json:"spec"`
	Unit         string          `json:"unit"`
	SupplierName string          `json:"supplier_name"`
	UnitPrice    decimal.Decimal `json:"unit_price"`
	Quantity     uint32          `json:"quantity"`
	PriceReason  string          `json:"price_reason"`
	DealAt       time.Time       `json:"deal_at"`
	// 供应商是谁引入、谁审核的；SelfIntroduced = 引入人就是这笔的采购员。都是数据库里查的，不是模型说的
	SupplierID     uint64 `json:"supplier_id"`
	IntroducedBy   string `json:"introduced_by"`
	ReviewedBy     string `json:"reviewed_by"`
	SelfIntroduced bool   `json:"self_introduced"`
}

// Anomalies 一次扫描的全部结果：异常的在前，风险高的在前，偏离大的在前。
func (r *PriceScanRepository) Anomalies(ctx context.Context, scanID uint64) ([]AnomalyRow, error) {
	list := []AnomalyRow{}
	err := r.db.WithContext(ctx).Table("price_anomaly a").
		Select(`a.*, pi.po_id, po.po_no, COALESCE(u.real_name, '') AS buyer_name, pi.material_id, pi.material_name, pi.spec, pi.unit,
			COALESCE(s.name, '') AS supplier_name, pi.unit_price, pi.quantity, pi.price_reason, pi.created_at AS deal_at,
			po.supplier_id, COALESCE(iu.real_name, '') AS introduced_by, COALESCE(ru.real_name, '') AS reviewed_by,
			COALESCE(s.created_by = po.buyer_id, 0) AS self_introduced`).
		Joins("JOIN po_item pi ON pi.id = a.po_item_id").
		Joins("JOIN purchase_order po ON po.id = pi.po_id").
		Joins("LEFT JOIN supplier s ON s.id = po.supplier_id").
		Joins("LEFT JOIN user u ON u.id = po.buyer_id").
		Joins("LEFT JOIN user iu ON iu.id = s.created_by").
		Joins("LEFT JOIN user ru ON ru.id = s.reviewed_by").
		Where("a.scan_id = ?", scanID).
		Order("FIELD(a.verdict, 1, 3, 2), a.level DESC, ABS(a.deviation_pct) DESC").Scan(&list).Error
	return list, err
}

// ---------- 给 DeepSeek 调研用的只读查询 ----------

// SupplierProfile 供应商档案：谁引入、谁审核、什么时候来的。
type SupplierProfile struct {
	ID             uint64     `json:"supplier_id"`
	Name           string     `json:"name"`
	IntroducedByID uint64     `json:"introduced_by_id"`
	IntroducedBy   string     `json:"introduced_by"`
	IntroducedAt   time.Time  `json:"introduced_at"`
	ReviewedBy     string     `json:"reviewed_by"`
	ReviewedAt     *time.Time `json:"reviewed_at"`
	ReviewNote     string     `json:"review_note"`
}

func (r *PriceScanRepository) SupplierProfile(ctx context.Context, id uint64) (*SupplierProfile, error) {
	var p SupplierProfile
	err := r.db.WithContext(ctx).Table("supplier s").
		Select(`s.id, s.name, s.created_by AS introduced_by_id, COALESCE(iu.real_name, '') AS introduced_by, s.created_at AS introduced_at,
			COALESCE(ru.real_name, '') AS reviewed_by, s.reviewed_at, s.review_note`).
		Joins("LEFT JOIN user iu ON iu.id = s.created_by").
		Joins("LEFT JOIN user ru ON ru.id = s.reviewed_by").
		Where("s.id = ?", id).Take(&p).Error
	return &p, err
}

// QuoteRow 某个物料现在的一家报价。
type QuoteRow struct {
	Supplier  string          `json:"supplier"`
	Price     decimal.Decimal `json:"price"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func (r *PriceScanRepository) Quotes(ctx context.Context, materialID uint64) ([]QuoteRow, error) {
	list := []QuoteRow{}
	err := r.db.WithContext(ctx).Table("supplier_quote q").Select("s.name AS supplier, q.price, q.updated_at").
		Joins("JOIN supplier s ON s.id = q.supplier_id").
		Where("q.material_id = ? AND q.status = ? AND s.status = ?", materialID, model.QuoteActive, model.SupplierActive).
		Order("q.price").Scan(&list).Error
	return list, err
}

// OrderTrail 一笔成交的来龙去脉：谁申请、为什么买、谁批的、收没收货、付没付款。
type OrderTrail struct {
	PONo         string          `json:"po_no" gorm:"column:po_no"`
	Title        string          `json:"request_title"`
	Reason       string          `json:"request_reason"`
	Requester    string          `json:"requester"`
	Buyer        string          `json:"buyer"`
	EstPrice     decimal.Decimal `json:"estimated_price"` // 申请时系统按各家报价均价估的单价
	UnitPrice    decimal.Decimal `json:"unit_price"`
	Quantity     uint32          `json:"quantity"`
	ReceivedQty  uint32          `json:"received_qty"`
	BuyerNote    string          `json:"buyer_note"`
	OrderedAt    time.Time       `json:"ordered_at"`
	PRID         uint64          `json:"-" gorm:"column:pr_id"`
	POID         uint64          `json:"-" gorm:"column:po_id"`
	Approvals    []TrailApproval `json:"approvals" gorm:"-"`
	PaidInvoices int64           `json:"paid_invoices" gorm:"-"`
}

type TrailApproval struct {
	Approver string     `json:"approver"`
	Comment  string     `json:"comment"`
	ActedAt  *time.Time `json:"acted_at"`
}

func (r *PriceScanRepository) OrderTrail(ctx context.Context, itemID uint64) (*OrderTrail, error) {
	db := r.db.WithContext(ctx)
	var t OrderTrail
	err := db.Table("po_item pi").
		Select(`po.po_no, po.id AS po_id, pr.id AS pr_id, pr.title, pr.reason, COALESCE(ru.real_name, '') AS requester,
			COALESCE(bu.real_name, '') AS buyer, COALESCE(ri.est_price, 0) AS est_price, pi.unit_price, pi.quantity, pi.received_qty,
			pi.price_reason AS buyer_note, po.created_at AS ordered_at`).
		Joins("JOIN purchase_order po ON po.id = pi.po_id").
		Joins("JOIN purchase_request pr ON pr.id = po.pr_id").
		Joins("LEFT JOIN pr_item ri ON ri.pr_id = pr.id AND ri.material_id = pi.material_id").
		Joins("LEFT JOIN user ru ON ru.id = pr.requester_id").
		Joins("LEFT JOIN user bu ON bu.id = po.buyer_id").
		Where("pi.id = ?", itemID).Take(&t).Error
	if err != nil {
		return nil, err
	}
	t.Approvals = []TrailApproval{}
	if err := db.Table("approval_record a").Select("COALESCE(u.real_name, '') AS approver, a.comment, a.acted_at").
		Joins("LEFT JOIN user u ON u.id = a.approver_id").
		Where("a.pr_id = ?", t.PRID).Order("a.step_no").Scan(&t.Approvals).Error; err != nil {
		return nil, err
	}
	err = db.Model(&model.Invoice{}).Where("po_id = ? AND pay_status = ?", t.POID, model.Paid).Count(&t.PaidInvoices).Error
	return &t, err
}
