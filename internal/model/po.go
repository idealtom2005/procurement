package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// Supplier 对应表 supplier。下单时检查是不是启用状态；4-6 加了查详情、修改；6-1 加了引入、准入审核、停用。
type Supplier struct {
	ID           uint64     `json:"id"`
	Code         string     `json:"code"`
	Name         string     `json:"name"`
	ContactName  string     `json:"contact_name"`
	ContactPhone string     `json:"contact_phone"`
	Status       int8       `json:"status"`      // 1 待审核 2 启用 3 驳回 4 停用
	CreatedBy    uint64     `json:"created_by"`  // 引入人（采购员）
	ReviewedBy   *uint64    `json:"reviewed_by"` // 审核人（管理员），不能是引入人
	ReviewedAt   *time.Time `json:"reviewed_at"`
	ReviewNote   string     `json:"review_note"`
	CreatedAt    time.Time  `json:"created_at"`
	// 页面显示用，不是列：准入审核要看得出"谁引入、谁审核"（审核人不能是引入人）
	CreatedByName  string `json:"created_by_name" gorm:"-"`
	ReviewedByName string `json:"reviewed_by_name" gorm:"-"`
}

func (Supplier) TableName() string { return "supplier" }

const (
	SupplierPending  int8 = 1 // 待审核
	SupplierActive   int8 = 2 // 启用
	SupplierRejected int8 = 3 // 驳回
	SupplierDisabled int8 = 4 // 停用
)

// POStatus 对应 purchase_order.status
type POStatus int8

const (
	POPending   POStatus = 0 // 待下单（4-8）：申请批准后生成，抄了明细，供应商、价格等陈七填
	POWaiting   POStatus = 1 // 待收货
	POPartial   POStatus = 2 // 部分收货
	POReceived  POStatus = 3 // 已收齐
	POCompleted POStatus = 4 // 已完成：发票全部匹配通过
	POCancelled POStatus = 5 // 已取消
)

// PurchaseOrder 对应表 purchase_order（订单头）。
type PurchaseOrder struct {
	ID          uint64          `json:"id"`
	PONo        string          `json:"po_no" gorm:"column:po_no"`
	PRID        uint64          `json:"pr_id" gorm:"column:pr_id"`
	SupplierID  uint64          `json:"supplier_id"`
	BuyerID     uint64          `json:"buyer_id"`
	TotalAmount decimal.Decimal `json:"total_amount"`
	Status      POStatus        `json:"status"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	Items       []POItem        `json:"items,omitempty" gorm:"foreignKey:POID"`
	// 6-1：详情里带上收货单和发票（design.md 第 6 节），列表不带
	Shipments    []Shipment     `json:"shipments,omitempty" gorm:"foreignKey:POID"` // 6-1
	Receipts     []GoodsReceipt `json:"receipts,omitempty" gorm:"foreignKey:POID"`
	Invoices     []Invoice      `json:"invoices,omitempty" gorm:"foreignKey:POID"`
	SupplierName string         `json:"supplier_name" gorm:"-"` // 页面显示用，不是列
	BuyerName    string         `json:"buyer_name" gorm:"-"`
	PRNo         string         `json:"pr_no" gorm:"-"`
	PRTitle      string         `json:"pr_title" gorm:"-"`
	RequesterID  uint64         `json:"requester_id" gorm:"-"`
}

func (PurchaseOrder) TableName() string { return "purchase_order" }

// POItem 对应表 po_item。名称、规格、单位、单价是下单那一刻的快照：订单是合同，物料以后改了也不跟着变。
type POItem struct {
	ID           uint64          `json:"id"`
	POID         uint64          `json:"po_id" gorm:"column:po_id"`
	MaterialID   uint64          `json:"material_id"`
	MaterialName string          `json:"material_name"`
	Spec         string          `json:"spec"`
	Unit         string          `json:"unit"`
	Quantity     uint32          `json:"quantity"`
	ShippedQty   uint32          `json:"shipped_qty"` // 6-1：累计已发（供应商按物料分批发），已收不能超过它
	UnitPrice    decimal.Decimal `json:"unit_price"`
	Amount       decimal.Decimal `json:"amount"`
	PriceReason  string          `json:"price_reason"` // 6-1：没选这个物料当前最低报价时的理由
	ReceivedQty  uint32          `json:"received_qty"` // 累计已收
	InvoicedQty  uint32          `json:"invoiced_qty"` // 累计已开票且匹配通过
	CreatedAt    time.Time       `json:"-"`
	UpdatedAt    time.Time       `json:"-"`
}

func (POItem) TableName() string { return "po_item" }

// GoodsReceipt 对应表 goods_receipt：一次到货一张。
type GoodsReceipt struct {
	ID         uint64    `json:"id"`
	GRNo       string    `json:"gr_no" gorm:"column:gr_no"`
	POID       uint64    `json:"po_id" gorm:"column:po_id"`
	ReceiverID uint64    `json:"receiver_id"`
	ReceivedAt time.Time `json:"received_at"`
	CreatedAt  time.Time `json:"-"`
	UpdatedAt  time.Time `json:"-"`
	Items      []GRItem  `json:"items" gorm:"foreignKey:GRID"`
}

func (GoodsReceipt) TableName() string { return "goods_receipt" }

type GRItem struct {
	ID        uint64    `json:"id"`
	GRID      uint64    `json:"gr_id" gorm:"column:gr_id"`
	POItemID  uint64    `json:"po_item_id"`
	Quantity  uint32    `json:"quantity"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

func (GRItem) TableName() string { return "gr_item" }

// MatchStatus 对应 invoice.match_status
type MatchStatus int8

const (
	MatchPending MatchStatus = 1 // 待匹配
	MatchPassed  MatchStatus = 2 // 匹配通过
	MatchFailed  MatchStatus = 3 // 有差异
)

// Invoice 对应表 invoice。
type Invoice struct {
	ID          uint64          `json:"id"`
	InvoiceNo   string          `json:"invoice_no"`
	SupplierID  uint64          `json:"supplier_id"`
	POID        uint64          `json:"po_id" gorm:"column:po_id"`
	TotalAmount decimal.Decimal `json:"total_amount"`
	InvoiceDate time.Time       `json:"invoice_date"`
	MatchStatus MatchStatus     `json:"match_status"`
	MatchNote   string          `json:"match_note"`
	PayStatus   int8            `json:"pay_status"` // 6-1：0 未付款 1 已付款（只有匹配通过的能付）
	PaidAt      *time.Time      `json:"paid_at"`
	PaidBy      *uint64         `json:"paid_by"`
	CreatedBy   uint64          `json:"created_by"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"-"`
	Items       []InvoiceItem   `json:"items" gorm:"foreignKey:InvoiceID"`
}

func (Invoice) TableName() string { return "invoice" }

type InvoiceItem struct {
	ID        uint64          `json:"id"`
	InvoiceID uint64          `json:"invoice_id"`
	POItemID  uint64          `json:"po_item_id"`
	Quantity  uint32          `json:"quantity"`
	UnitPrice decimal.Decimal `json:"unit_price"`
	Amount    decimal.Decimal `json:"amount"`
	CreatedAt time.Time       `json:"-"`
	UpdatedAt time.Time       `json:"-"`
}

func (InvoiceItem) TableName() string { return "invoice_item" }

// Shipment 对应表 shipment（6-1）：供应商发一次货一张，和收货单对称。
type Shipment struct {
	ID        uint64         `json:"id"`
	ShipNo    string         `json:"ship_no"`
	POID      uint64         `json:"po_id" gorm:"column:po_id"`
	ShipperID uint64         `json:"shipper_id"`
	ShippedAt time.Time      `json:"shipped_at"`
	CreatedAt time.Time      `json:"-"`
	UpdatedAt time.Time      `json:"-"`
	Items     []ShipmentItem `json:"items" gorm:"foreignKey:ShipmentID"`
}

func (Shipment) TableName() string { return "shipment" }

type ShipmentItem struct {
	ID         uint64    `json:"id"`
	ShipmentID uint64    `json:"shipment_id"`
	POItemID   uint64    `json:"po_item_id"`
	Quantity   uint32    `json:"quantity"`
	CreatedAt  time.Time `json:"-"`
	UpdatedAt  time.Time `json:"-"`
}

func (ShipmentItem) TableName() string { return "shipment_item" }

const (
	Unpaid int8 = 0
	Paid   int8 = 1
)
