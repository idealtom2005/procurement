package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// PriceScan 对应表 price_scan：扫一次异常成交价一行。
type PriceScan struct {
	ID               uint64         `json:"id"`
	CreatedBy        uint64         `json:"created_by"`
	Model            string         `json:"model"`
	Days             int            `json:"days"`
	DealCount        int            `json:"deal_count"`
	MaterialCount    int            `json:"material_count"`
	CandidateCount   int            `json:"candidate_count"`
	SkippedCount     int            `json:"skipped_count"`
	PromptTokens     int            `json:"prompt_tokens"`
	CompletionTokens int            `json:"completion_tokens"`
	DurationMs       int64          `json:"duration_ms"`
	CreatedAt        time.Time      `json:"created_at"`
	Anomalies        []PriceAnomaly `json:"-" gorm:"foreignKey:ScanID"` // 存的时候一起插入；读的时候另外连表查
}

func (PriceScan) TableName() string { return "price_scan" }

// Verdict 对应 price_anomaly.verdict
type Verdict int8

const (
	VerdictAbnormal Verdict = 1 // 异常
	VerdictNormal   Verdict = 2 // 正常：偏离大，但有合理解释
	VerdictUnsure   Verdict = 3 // 模型没给出结论，要人看
)

// Evidence 一条依据。
type Evidence struct {
	Source   string `json:"source"`   // 来自哪个查询，如"供应商档案"
	Text     string `json:"text"`     // 模型写的说明
	Verified bool   `json:"verified"` // 里面的数字都能在查询结果里找到；找不到的页面上会提醒人核对
}

// PriceAnomaly 对应表 price_anomaly：一笔偏离大的成交，和模型对它的判断。
type PriceAnomaly struct {
	ID            uint64           `json:"id"`
	ScanID        uint64           `json:"-"`
	POItemID      uint64           `json:"po_item_id" gorm:"column:po_item_id"`
	BaselinePrice decimal.Decimal  `json:"baseline_price"`
	PeerPrice     *decimal.Decimal `json:"peer_price"`
	DeviationPct  decimal.Decimal  `json:"deviation_pct"`
	Verdict       Verdict          `json:"verdict"`
	Level         int8             `json:"level"`
	Reason        string           `json:"reason"`
	Evidence      []Evidence       `json:"evidence" gorm:"serializer:json"` // serializer:json：存进 JSON 列，读出来再还原
	Steps         []string         `json:"steps" gorm:"serializer:json"`
	CreatedAt     time.Time        `json:"-"`
}

func (PriceAnomaly) TableName() string { return "price_anomaly" }
