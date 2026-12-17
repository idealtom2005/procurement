package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// Quote 对应表 supplier_quote（6-1）：一家供应商对一个物料的报价。
// 申请时取各家有效报价的均价做预估；下单时采购员按物料选供应商，成交价就是这家的报价。
type Quote struct {
	ID           uint64          `json:"id"`
	SupplierID   uint64          `json:"supplier_id"`
	MaterialID   uint64          `json:"material_id"`
	Price        decimal.Decimal `json:"price"`
	Status       int8            `json:"status"` // 1 有效 2 下架
	CreatedAt    time.Time       `json:"-"`
	UpdatedAt    time.Time       `json:"updated_at"`
	MaterialName string          `json:"material_name,omitempty" gorm:"-"` // 页面显示用
	MaterialSpec string          `json:"material_spec,omitempty" gorm:"-"`
	MaterialUnit string          `json:"material_unit,omitempty" gorm:"-"`
	SupplierName string          `json:"supplier_name,omitempty" gorm:"-"`
}

func (Quote) TableName() string { return "supplier_quote" }

const (
	QuoteActive  int8 = 1
	QuoteOffline int8 = 2
)
