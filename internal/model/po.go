package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// Supplier 对应表 supplier。下单时检查是不是启用状态；4-6 加了查详情、修改。
type Supplier struct {
	ID           uint64 `json:"id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	ContactName  string `json:"contact_name"`
	ContactPhone string `json:"contact_phone"`
	Status       int8   `json:"status"` // 1 待审核 2 启用 3 驳回 4 停用
}

func (Supplier) TableName() string { return "supplier" }

const SupplierActive int8 = 2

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
	UnitPrice    decimal.Decimal `json:"unit_price"`
	Amount       decimal.Decimal `json:"amount"`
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
	CreatedBy   uint64          `json:"created_by"`
	CreatedAt   time.Time       `json:"-"`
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
