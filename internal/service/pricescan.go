package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"

	"procurement/internal/apperr"
	"procurement/internal/llm"
	"procurement/internal/model"
	"procurement/internal/repository"
)

// 异常成交价扫描（审批人、管理员）。分两步：
//  1. 程序算：每笔成交和同一物料其他成交的中位价比，偏离 15% 以上的挑出来。算数不交给模型，它会算错，也省 token
//  2. DeepSeek 调研：挑出来的每个物料，模型自己调只读工具（pricescan_tools.go）查成交、查供应商是谁引入的、
//     查采购员经手过哪些单，再下结论、一条条写依据
//
// 价格、百分比、"供应商是不是这个采购员引入的"都来自数据库；模型给的是结论、风险和依据。它判成正常的也存下来，人可以复查。
// 结论只是线索，不自动处罚谁、不改任何单据。
const (
	scanDays         = 180 // 看最近多少天的成交
	scanMinOthers    = 3   // 同一物料至少还有几笔别的成交才比得出来
	scanPeerDays     = 30  // "同期"：前后多少天
	scanMaxDeals     = 40  // 每个物料最多给模型看多少笔最近的成交
	scanMaxMaterials = 24  // 一次最多调研几个物料，防止数据一多就花很多钱
	scanParallel     = 4   // 同时调研几个物料
	scanMaxSteps     = 8   // 一个物料最多和模型来回几轮
)

var scanThreshold = decimal.NewFromInt(15) // 偏离百分之几以上才交给模型

// priceJudge 判断异常的大模型。测试里换成假的。
type priceJudge interface {
	Chat(ctx context.Context, messages []llm.Message, tools []llm.Tool) (llm.Message, llm.Usage, error)
}

// ScanEvent 扫描进度，推给页面：哪个物料、正在查什么。
type ScanEvent struct {
	Type     string `json:"type"` // start（挑出多少个物料）/ step（查了一下）/ material（一个物料调研完）
	Material string `json:"material,omitempty"`
	Text     string `json:"text,omitempty"`
	Total    int    `json:"total"`
}

type PriceScanService struct {
	repo  *repository.PriceScanRepository
	users *repository.UserRepository
	judge priceJudge // nil = 没配大模型的密钥
	model string     // 固定用哪个模型
	rdb   *redis.Client
}

func NewPriceScanService(repo *repository.PriceScanRepository, users *repository.UserRepository, judge priceJudge, model string, rdb *redis.Client) *PriceScanService {
	return &PriceScanService{repo: repo, users: users, judge: judge, model: model, rdb: rdb}
}

// PriceScanView 最近一次扫描的结果。
type PriceScanView struct {
	*model.PriceScan
	CreatedByName string                  `json:"created_by_name"`
	Items         []repository.AnomalyRow `json:"items"`
	Deals         []repository.Deal       `json:"deals"` // 结果里出现的那些物料的全部成交，页面画价格走势用
}

// Latest 最近一次扫描；没扫过返回 nil。
func (s *PriceScanService) Latest(ctx context.Context) (*PriceScanView, error) {
	scan, err := s.repo.Latest(ctx)
	if err != nil || scan == nil {
		return nil, err
	}
	v := &PriceScanView{PriceScan: scan, Deals: []repository.Deal{}}
	if v.Items, err = s.repo.Anomalies(ctx, scan.ID); err != nil {
		return nil, err
	}
	if u, err := s.users.GetByID(ctx, scan.CreatedBy); err == nil {
		v.CreatedByName = u.RealName
	}
	var ids []uint64
	for _, it := range v.Items {
		if !slices.Contains(ids, it.MaterialID) {
			ids = append(ids, it.MaterialID)
		}
	}
	if len(ids) > 0 {
		v.Deals, err = s.repo.Deals(ctx, scan.CreatedAt.AddDate(0, 0, -scan.Days), scan.CreatedAt, ids)
	}
	return v, err
}

// Run 扫一次并存下结果。要等模型调研，通常半分钟到两分钟；emit 把进度推给页面。
func (s *PriceScanService) Run(ctx context.Context, by Caller, emit func(ScanEvent)) (*PriceScanView, error) {
	if s.judge == nil {
		return nil, apperr.Unavailable("没有配置大模型，不能扫描")
	}
	user, err := s.users.GetByID(ctx, by.ID)
	if err != nil {
		return nil, err
	}
	// 同一时间只扫一个：两个人同时点，第二个直接提示，不重复花钱。Redis 坏了就不挡（和幂等中间件一样）
	const lock = "price-scan:lock"
	if got, err := s.rdb.SetNX(ctx, lock, by.ID, 5*time.Minute).Result(); err != nil {
		slog.WarnContext(ctx, "price scan lock failed", "err", err)
	} else if !got {
		return nil, apperr.Conflict("正在扫描，请等这一次结束")
	} else {
		defer s.rdb.Del(context.WithoutCancel(ctx), lock)
	}
	// 用户中途关了页面也扫完存下来：钱已经花了。总共最多 4 分钟（锁 5 分钟，nginx 也等 5 分钟）
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Minute)
	defer cancel()
	ctx = llm.WithModel(llm.WithUser(ctx, user.Username), s.model) // 网关按点扫描的人计 token

	start := time.Now()
	deals, err := s.repo.Deals(ctx, start.AddDate(0, 0, -scanDays), start, nil)
	if err != nil {
		return nil, err
	}
	all, materials := findSuspects(deals)
	groups := all[:min(len(all), scanMaxMaterials)]
	scan := &model.PriceScan{CreatedBy: by.ID, Days: scanDays, DealCount: len(deals), MaterialCount: materials, CreatedAt: start}
	for i, g := range all {
		if i < len(groups) {
			scan.CandidateCount += len(g.suspects)
		} else {
			scan.SkippedCount += len(g.suspects)
		}
	}
	var mu sync.Mutex // 几个 goroutine 同时推进度、同时累加 token
	send := func(e ScanEvent) {
		mu.Lock()
		defer mu.Unlock()
		emit(e)
	}
	send(ScanEvent{Type: "start", Total: len(groups)})

	results := make([][]model.PriceAnomaly, len(groups)) // 各写各的下标，不用加锁
	errs := make([]error, len(groups))
	slots := make(chan struct{}, scanParallel) // 带缓冲的 channel 当信号量：放得进去才能开工，最多同时 4 个
	var wg sync.WaitGroup
	for i, g := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			defer func() { // 这里不在请求的 goroutine 里，Recovery 中间件接不住，panic 会让整个进程退出
				if p := recover(); p != nil {
					errs[i] = fmt.Errorf("调研时 panic: %v", p)
				}
			}()
			iv := &investigation{repo: s.repo, group: g, all: all, deals: deals, emit: send}
			results[i], errs[i] = iv.run(ctx, s.judge)
			if fatal(errs[i]) {
				cancel() // 密钥不对、没余额：其他物料也不用试了
			}
			mu.Lock()
			scan.PromptTokens += iv.usage.PromptTokens
			scan.CompletionTokens += iv.usage.CompletionTokens
			scan.Model = cmp.Or(scan.Model, iv.model)
			mu.Unlock()
			send(ScanEvent{Type: "material", Material: g.name()})
		}()
	}
	wg.Wait()

	if i := slices.IndexFunc(errs, fatal); i >= 0 {
		return nil, scanError(errs[i])
	}
	failed := 0
	for i, g := range groups {
		if errs[i] != nil { // 个别物料没调研成：记成"没有结论"让人看，不丢掉其他物料的结果
			failed++
			slog.WarnContext(ctx, "price scan material failed", "material", g.name(), "err", errs[i])
			results[i] = g.unsure("这次调研没有完成，请人工核对或重新扫描")
		}
		scan.Anomalies = append(scan.Anomalies, results[i]...)
	}
	if failed > 0 && failed == len(groups) {
		return nil, scanError(errs[0])
	}
	scan.DurationMs = time.Since(start).Milliseconds()
	save := context.WithoutCancel(ctx)
	if err := s.repo.Save(save, scan); err != nil {
		return nil, err
	}
	slog.InfoContext(ctx, "price scan done", "deals", scan.DealCount, "candidates", scan.CandidateCount, "failed_materials", failed,
		"tokens", scan.PromptTokens+scan.CompletionTokens, "ms", scan.DurationMs)
	return s.Latest(save)
}

// ---------- 第 1 步：程序挑出偏离大的 ----------

// suspect 一笔偏离大的成交。
type suspect struct {
	deal      repository.Deal
	baseline  decimal.Decimal  // 同一物料其他成交的中位价
	peer      *decimal.Decimal // 前后 30 天其他供应商的中位价
	deviation decimal.Decimal  // 偏离百分之几，高为正
}

// suspectGroup 一个物料：它的全部成交，和其中偏离大的。
type suspectGroup struct {
	deals    []repository.Deal
	suspects []suspect
}

// findSuspects 按物料分组，挑出偏离大的。返回有嫌疑的物料（偏离最大的在前）和一共看了几个物料。
func findSuspects(deals []repository.Deal) ([]suspectGroup, int) {
	byMaterial := map[uint64][]repository.Deal{}
	for _, d := range deals {
		byMaterial[d.MaterialID] = append(byMaterial[d.MaterialID], d)
	}
	var out []suspectGroup
	for _, list := range byMaterial {
		if len(list) < scanMinOthers+1 {
			continue
		}
		sorted := make([]decimal.Decimal, len(list))
		for i, d := range list {
			sorted[i] = d.UnitPrice
		}
		slices.SortFunc(sorted, decimal.Decimal.Cmp)
		g := suspectGroup{deals: list}
		for _, d := range list {
			// 用中位数不用平均数：一笔 10 倍的离谱价会把平均数拉高，中位数不受影响
			base := medianWithout(sorted, d.UnitPrice)
			if !base.IsPositive() {
				continue
			}
			dev := d.UnitPrice.Sub(base).Div(base).Mul(decimal.NewFromInt(100)).Round(1)
			if dev.Abs().LessThan(scanThreshold) {
				continue
			}
			g.suspects = append(g.suspects, suspect{deal: d, baseline: base, peer: peerMedian(list, d), deviation: dev})
		}
		if len(g.suspects) > 0 {
			out = append(out, g)
		}
	}
	worst := func(g suspectGroup) decimal.Decimal {
		return slices.MaxFunc(g.suspects, func(a, b suspect) int { return a.deviation.Abs().Cmp(b.deviation.Abs()) }).deviation.Abs()
	}
	slices.SortFunc(out, func(a, b suspectGroup) int {
		return cmp.Or(worst(b).Cmp(worst(a)), cmp.Compare(a.deals[0].MaterialID, b.deals[0].MaterialID))
	})
	return out, len(byMaterial)
}

func median(sorted []decimal.Decimal) decimal.Decimal {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return sorted[n/2-1].Add(sorted[n/2]).Div(decimal.NewFromInt(2)).Round(2)
}

// medianWithout 去掉一个 price 以后剩下的中位数：自己不能当自己的参照。sorted 已经从小到大排好，不改动它。
func medianWithout(sorted []decimal.Decimal, price decimal.Decimal) decimal.Decimal {
	skip, _ := slices.BinarySearchFunc(sorted, price, decimal.Decimal.Cmp)
	at := func(i int) decimal.Decimal {
		if i >= skip {
			i++
		}
		return sorted[i]
	}
	n := len(sorted) - 1
	if n%2 == 1 {
		return at(n / 2)
	}
	return at(n/2 - 1).Add(at(n / 2)).Div(decimal.NewFromInt(2)).Round(2)
}

// peerMedian 同一时期其他供应商卖多少：分得清"只有这家涨"还是"大家都涨"。
func peerMedian(list []repository.Deal, d repository.Deal) *decimal.Decimal {
	var prices []decimal.Decimal
	for _, o := range list {
		if o.SupplierName != d.SupplierName && o.CreatedAt.Sub(d.CreatedAt).Abs() <= scanPeerDays*24*time.Hour {
			prices = append(prices, o.UnitPrice)
		}
	}
	if len(prices) == 0 {
		return nil
	}
	slices.SortFunc(prices, decimal.Decimal.Cmp)
	m := median(prices)
	return &m
}

func (g suspectGroup) name() string {
	return strings.TrimSpace(g.deals[0].MaterialName + " " + g.deals[0].Spec)
}

// anomaly 一行结果的底子：数字是程序算的，结论先写成"没有结论"，模型给了再改。
func (c suspect) anomaly(reason string) model.PriceAnomaly {
	return model.PriceAnomaly{POItemID: c.deal.ItemID, BaselinePrice: c.baseline, PeerPrice: c.peer, DeviationPct: c.deviation,
		Verdict: model.VerdictUnsure, Reason: reason, Evidence: []model.Evidence{}, Steps: []string{}}
}

func (g suspectGroup) unsure(reason string) []model.PriceAnomaly {
	out := make([]model.PriceAnomaly, len(g.suspects))
	for i, c := range g.suspects {
		out[i] = c.anomaly(reason)
	}
	return out
}

// fatal 换个物料再试也一样会失败的错：密钥不对、没余额、额度用完、模型停用。
func fatal(err error) bool {
	var se *llm.StatusError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Reason() {
	case "upstream_balance", "upstream_auth", "provider_not_configured": // 网关说的：它那边的 DeepSeek 账号有问题
		return true
	}
	return slices.Contains([]int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound}, se.Code)
}

// scanError 把 DeepSeek 的报错翻成人话，原文只进日志。
func scanError(err error) error {
	var se *llm.StatusError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return apperr.Unavailable("DeepSeek 太久没有回答，这次没扫完，请稍后再试")
	case errors.As(err, &se) && se.QuotaExceeded():
		return apperr.Unavailable("你在 DeepSeek 上的额度用完了，请联系管理员在 AI 网关里调整")
	case errors.As(err, &se) && se.Code == http.StatusNotFound:
		return apperr.Unavailable("DeepSeek 模型现在不能用，请到 AI 网关里检查它有没有停用")
	case errors.As(err, &se) && (se.Reason() == "upstream_auth" || se.Reason() == "provider_not_configured"):
		return apperr.Unavailable("AI 网关里 DeepSeek 的密钥没填或不对，请到网关页面检查")
	case errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden):
		return apperr.Unavailable("大模型的密钥不对，请联系管理员检查配置")
	case errors.As(err, &se) && (se.Reason() == "upstream_balance" || se.Code == http.StatusPaymentRequired):
		return apperr.Unavailable("DeepSeek 账号余额不足，充值后再扫")
	case errors.As(err, &se) && se.Code == http.StatusTooManyRequests:
		return apperr.Unavailable("DeepSeek 限流了，等一分钟再试")
	default:
		return apperr.Unavailable("DeepSeek 暂时用不了，请稍后再试")
	}
}
