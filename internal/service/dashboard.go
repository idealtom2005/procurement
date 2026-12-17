package service

import (
	"context"
	"time"

	"procurement/internal/repository"
)

// DashboardService 管理员看板（6-1）：几条汇总查询拼成一个结果，页面一次请求拿到全部数据。
type DashboardService struct {
	repo *repository.DashboardRepository
}

func NewDashboardService(repo *repository.DashboardRepository) *DashboardService {
	return &DashboardService{repo: repo}
}

type Dashboard struct {
	repository.Totals                 // 嵌入：Totals 的三个字段直接出现在 JSON 顶层
	PendingSuppliers  int64           `json:"pending_suppliers"`
	StatusCounts      []repository.KV `json:"status_counts"` // k 是申请状态 1～6
	Daily             []repository.KV `json:"daily"`         // 近 30 天每天新建数，k 是日期
	Backlog           []repository.KV `json:"backlog"`       // 待审批积压，k 是审批级别
}

func (s *DashboardService) Get(ctx context.Context) (*Dashboard, error) {
	var d Dashboard
	var err error
	if d.Totals, err = s.repo.Totals(ctx); err != nil {
		return nil, err
	}
	if d.PendingSuppliers, err = s.repo.PendingSuppliers(ctx); err != nil {
		return nil, err
	}
	if d.StatusCounts, err = s.repo.StatusCounts(ctx); err != nil {
		return nil, err
	}
	if d.Backlog, err = s.repo.Backlog(ctx); err != nil {
		return nil, err
	}
	// 近 30 天：今天往前数 29 天的零点开始；没有申请的日子补 0，折线才是连续的
	y, m, dd := time.Now().Date()
	today := time.Date(y, m, dd, 0, 0, 0, 0, time.Local)
	since := today.AddDate(0, 0, -29)
	rows, err := s.repo.DailyCreated(ctx, since)
	if err != nil {
		return nil, err
	}
	got := map[string]int64{}
	for _, r := range rows {
		got[r.K] = r.N
	}
	for i := 0; i < 30; i++ {
		k := since.AddDate(0, 0, i).Format("2006-01-02")
		d.Daily = append(d.Daily, repository.KV{K: k, N: got[k]})
	}
	return &d, nil
}
