package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// 金额一律用 decimal.Decimal，对应 DECIMAL(14,2)。float64 是二进制小数，0.1 存不准，加起来会差几分钱。

// Material 对应表 material。骨架只读它：建申请时取参考价、下单时抄快照。
type Material struct {
	ID       uint64          `json:"id"`
	Code     string          `json:"code"`
	Name     string          `json:"name"`
	Spec     string          `json:"spec"`
	Unit     string          `json:"unit"`
	Category string          `json:"category"`
	RefPrice decimal.Decimal `json:"ref_price"`
	Status   int8            `json:"status"` // 1 启用 2 停用
}

const (
	MaterialActive   int8 = 1
	MaterialDisabled int8 = 2
)

func (Material) TableName() string { return "material" }

// PRStatus 对应 purchase_request.status
type PRStatus int8

const (
	PRDraft     PRStatus = 1 // 草稿
	PRApproving PRStatus = 2 // 审批中
	PRApproved  PRStatus = 3 // 已批准
	PRRejected  PRStatus = 4 // 已驳回
	PRCancelled PRStatus = 5 // 已撤回
	PROrdered   PRStatus = 6 // 已下单
)

// PurchaseRequest 对应表 purchase_request（申请单头）。
// 列名大多由 GORM 自动转成蛇形；PRNo 这种连着大写的缩写自动转换不可靠，用 column 标签写明。
type PurchaseRequest struct {
	ID            uint64           `json:"id"`
	PRNo          string           `json:"pr_no" gorm:"column:pr_no"`
	Title         string           `json:"title"`
	Reason        string           `json:"reason"`
	RequesterID   uint64           `json:"requester_id"`
	TotalAmount   decimal.Decimal  `json:"total_amount"`
	Status        PRStatus         `json:"status"`
	CurrentStep   int8             `json:"current_step"`
	Version       uint32           `json:"version"`      // 4-3 乐观锁用，骨架只是每次 +1
	SubmittedAt   *time.Time       `json:"submitted_at"` // 指针：列可以是 NULL，nil 就对应 NULL
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
	RequesterName string           `json:"requester_name" gorm:"-"`                    // 6-1：给页面显示用，不是表里的列（gorm:"-"），service 查完再填
	Orders        []POBrief        `json:"orders,omitempty" gorm:"-"`                  // 6-1：这张申请生成的订单（按供应商拆成几张），详情才填
	Items         []PRItem         `json:"items,omitempty" gorm:"foreignKey:PRID"`     // 明细，Preload 时才填
	Approvals     []ApprovalRecord `json:"approvals,omitempty" gorm:"foreignKey:PRID"` // 审批记录，Preload 时才填
}

func (PurchaseRequest) TableName() string { return "purchase_request" }

// POBrief 申请详情里显示的订单摘要。
type POBrief struct {
	ID           uint64 `json:"id"`
	PONo         string `json:"po_no" gorm:"column:po_no"`
	Status       int8   `json:"status"`
	SupplierID   uint64 `json:"-"`
	BuyerID      uint64 `json:"-"`
	BuyerName    string `json:"buyer_name" gorm:"-"`
	SupplierName string `json:"supplier_name,omitempty" gorm:"-"` // 只给采购员、管理员：申请人看不到供应商
}

// PRItem 对应表 pr_item（申请明细）。
type PRItem struct {
	ID           uint64          `json:"id"`
	PRID         uint64          `json:"pr_id" gorm:"column:pr_id"`
	MaterialID   uint64          `json:"material_id"`
	Quantity     uint32          `json:"quantity"`
	EstPrice     decimal.Decimal `json:"est_price"`
	Amount       decimal.Decimal `json:"amount"`
	MaterialName string          `json:"material_name" gorm:"-"` // 6-1：页面显示用，不是列
	OrderedQty   uint32          `json:"ordered_qty" gorm:"-"`
	ShippedQty   uint32          `json:"shipped_qty" gorm:"-"`  // 供应商已发数量，申请人最多收到这么多   // 已经下单的数量（待下单不算），申请人按物料收货用
	ReceivedQty  uint32          `json:"received_qty" gorm:"-"` // 已收数量（各张订单加起来）
	CreatedAt    time.Time       `json:"-"`
	UpdatedAt    time.Time       `json:"-"`
}

func (PRItem) TableName() string { return "pr_item" }

// ApprovalStatus 对应 approval_record.status
type ApprovalStatus int8

const (
	ApprovalWaiting  ApprovalStatus = 0 // 未轮到
	ApprovalPending  ApprovalStatus = 1 // 待审批
	ApprovalPassed   ApprovalStatus = 2 // 通过
	ApprovalRejected ApprovalStatus = 3 // 驳回
	ApprovalClosed   ApprovalStatus = 4 // 已关闭（前面被驳回，后面的步骤关闭）
)

// ApprovalRecord 对应表 approval_record：提交时按金额一次生成全部步骤。
type ApprovalRecord struct {
	ID            uint64         `json:"id"`
	PRID          uint64         `json:"pr_id" gorm:"column:pr_id"`
	StepNo        int8           `json:"step_no"`
	RequiredLevel int8           `json:"required_level"`
	Status        ApprovalStatus `json:"status"`
	ApproverID    *uint64        `json:"approver_id"` // 审之前是 NULL
	Comment       string         `json:"comment"`
	ActedAt       *time.Time     `json:"acted_at"`
	ApproverName  string         `json:"approver_name" gorm:"-"` // 6-1：页面显示用，不是列
	CreatedAt     time.Time      `json:"-"`
	UpdatedAt     time.Time      `json:"-"`
}

func (ApprovalRecord) TableName() string { return "approval_record" }
