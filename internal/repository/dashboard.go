package repository

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/model"
)

// DashboardRepository 管理员看板的汇总查询（6-1）：全是只读的 COUNT / SUM / GROUP BY，直接查 MySQL。
type DashboardRepository struct {
	db *gorm.DB
}

func NewDashboardRepository(db *gorm.DB) *DashboardRepository { return &DashboardRepository{db: db} }

// Totals 申请总数、申请总金额（不算撤回的）、已批准金额（已批准 + 已下单）。
type Totals struct {
	PRCount        int64           `json:"pr_count"`
	PRAmount       decimal.Decimal `json:"pr_amount"`
	ApprovedAmount decimal.Decimal `json:"approved_amount"`
}

func (r *DashboardRepository) Totals(ctx context.Context) (Totals, error) {
	var t Totals
	err := r.db.WithContext(ctx).Model(&model.PurchaseRequest{}).
		Select(`COUNT(*) AS pr_count,
			COALESCE(SUM(CASE WHEN status <> ? THEN total_amount END), 0) AS pr_amount,
			COALESCE(SUM(CASE WHEN status IN ? THEN total_amount END), 0) AS approved_amount`,
			model.PRCancelled, []model.PRStatus{model.PRApproved, model.PROrdered}).
		Scan(&t).Error
	return t, err
}

// KV 分组统计的一行：键（状态、级别、日期）和数量。
type KV struct {
	K string `json:"k"`
	N int64  `json:"n"`
}

// StatusCounts 申请按状态分组（走 idx_status_created 的最左列）。
func (r *DashboardRepository) StatusCounts(ctx context.Context) ([]KV, error) {
	list := []KV{} // 空结果也返回 []，不返回 null
	err := r.db.WithContext(ctx).Model(&model.PurchaseRequest{}).
		Select("CAST(status AS CHAR) AS k, COUNT(*) AS n").Group("status").Order("status").Scan(&list).Error
	return list, err
}

// DailyCreated since 以来每天新建的申请数（没有申请的日子不出现，service 补 0）。
func (r *DashboardRepository) DailyCreated(ctx context.Context, since time.Time) ([]KV, error) {
	list := []KV{} // 空结果也返回 []，不返回 null
	err := r.db.WithContext(ctx).Model(&model.PurchaseRequest{}).
		Select("DATE_FORMAT(created_at, '%Y-%m-%d') AS k, COUNT(*) AS n").
		Where("created_at >= ?", since).Group("k").Order("k").Scan(&list).Error
	return list, err
}

// Backlog 待审批积压：每个审批级别有几条"待审批"（走 idx_level_status）。
func (r *DashboardRepository) Backlog(ctx context.Context) ([]KV, error) {
	list := []KV{} // 空结果也返回 []，不返回 null
	err := r.db.WithContext(ctx).Model(&model.ApprovalRecord{}).
		Select("CAST(required_level AS CHAR) AS k, COUNT(*) AS n").
		Where("status = ?", model.ApprovalPending).Group("required_level").Order("required_level").Scan(&list).Error
	return list, err
}

// PendingSuppliers 准入待审核的供应商数（走 idx_status）。
func (r *DashboardRepository) PendingSuppliers(ctx context.Context) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Supplier{}).Where("status = ?", model.SupplierPending).Count(&n).Error
	return n, err
}
