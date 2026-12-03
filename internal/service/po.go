package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/apperr"
	"procurement/internal/model"
	"procurement/internal/repository"
)

type POService struct {
	db        *gorm.DB
	prs       *repository.PRRepository
	pos       *repository.PORepository
	materials *repository.MaterialRepository
	suppliers *repository.SupplierRepository
}

func NewPOService(db *gorm.DB, prs *repository.PRRepository, pos *repository.PORepository,
	materials *repository.MaterialRepository, suppliers *repository.SupplierRepository) *POService {
	return &POService{db: db, prs: prs, pos: pos, materials: materials, suppliers: suppliers}
}

// ---------- 下单 ----------

// CreatePOInput：采购员比价后选定供应商，给申请里的每个物料填成交单价。
type CreatePOInput struct {
	PRID       uint64
	SupplierID uint64
	Prices     map[uint64]decimal.Decimal // 物料 id → 成交单价
}

// CreatePO 由已批准的申请下单：抄快照建订单 → 申请改成"已下单"，在同一个事务里。
func (s *POService) CreatePO(ctx context.Context, by Caller, in CreatePOInput) (*model.PurchaseOrder, error) {
	sup, err := s.suppliers.Get(ctx, in.SupplierID)
	if err != nil || sup.Status != model.SupplierActive {
		return nil, apperr.BadRequest("供应商不存在或未启用（只有准入审核通过的能下单）")
	}

	var po *model.PurchaseOrder
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs, pos := s.prs.WithTx(tx), s.pos.WithTx(tx)
		pr, err := prs.GetDetail(ctx, in.PRID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		if pr.Status != model.PRApproved {
			return apperr.ErrBadStatus // 没批完、已经下过单：409
		}

		ids := make([]uint64, 0, len(pr.Items))
		for _, it := range pr.Items {
			ids = append(ids, it.MaterialID)
		}
		mats, err := s.materials.GetByIDs(ctx, ids)
		if err != nil {
			return err
		}

		po = &model.PurchaseOrder{
			PONo: genNo("PO"), PRID: pr.ID, SupplierID: sup.ID, BuyerID: by.ID, Status: model.POWaiting,
		}
		for _, it := range pr.Items {
			price, found := in.Prices[it.MaterialID]
			if !found || !price.IsPositive() {
				return apperr.BadRequest(fmt.Sprintf("物料 %d 没有填成交单价", it.MaterialID))
			}
			m := mats[it.MaterialID]
			amount := price.Mul(decimal.NewFromInt(int64(it.Quantity)))
			po.Items = append(po.Items, model.POItem{
				MaterialID: m.ID, MaterialName: m.Name, Spec: m.Spec, Unit: m.Unit, // 快照
				Quantity: it.Quantity, UnitPrice: price, Amount: amount,
			})
			po.TotalAmount = po.TotalAmount.Add(amount)
		}
		if err := pos.CreatePO(ctx, po); err != nil {
			if isDuplicate(err) {
				return apperr.Conflict("这张申请已经下过单") // uk_pr_id 兜底
			}
			return err
		}
		return prs.Update(ctx, pr.ID, map[string]any{"status": model.PROrdered, "version": gorm.Expr("version + 1")})
	})
	if err != nil {
		return nil, err
	}
	return po, nil
}

// GetPO 订单详情。申请人只能看自己申请的订单。
func (s *POService) GetPO(ctx context.Context, by Caller, id uint64) (*model.PurchaseOrder, error) {
	po, err := s.pos.GetPO(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperr.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if by.Role == model.RoleRequester {
		pr, err := s.prs.Get(ctx, po.PRID)
		if err != nil {
			return nil, err
		}
		if pr.RequesterID != by.ID {
			return nil, apperr.ErrNotFound // 不是你申请的订单，当作不存在
		}
	}
	return po, nil
}

// ---------- 收货 ----------

// ReceiveLine 本次收货的一行：订单的哪一行、收了多少。
type ReceiveLine struct {
	POItemID uint64
	Quantity uint32
}

// Receive 申请人确认收货（可以分批）：检查 → 插收货单 → 累加已收 → 更新订单状态，在同一个事务里。
func (s *POService) Receive(ctx context.Context, by Caller, poID uint64, lines []ReceiveLine) (*model.GoodsReceipt, error) {
	if len(lines) == 0 {
		return nil, apperr.BadRequest("收货明细不能为空")
	}
	var gr *model.GoodsReceipt
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs, pos := s.prs.WithTx(tx), s.pos.WithTx(tx)
		po, err := getPO(ctx, pos, poID)
		if err != nil {
			return err
		}
		pr, err := prs.Get(ctx, po.PRID)
		if err != nil {
			return err
		}
		if pr.RequesterID != by.ID {
			return apperr.ErrNotFound // 只能确认自己申请的订单，别人的当作不存在；采购员连 receipt:confirm 权限点都没有
		}
		if po.Status != model.POWaiting && po.Status != model.POPartial {
			return apperr.ErrBadStatus
		}

		items := itemMap(po)
		gr = &model.GoodsReceipt{GRNo: genNo("GR"), POID: po.ID, ReceiverID: by.ID, ReceivedAt: time.Now()}
		for _, l := range lines {
			it, found := items[l.POItemID]
			if !found || l.Quantity == 0 {
				return apperr.BadRequest(fmt.Sprintf("订单行 %d 不存在或数量为 0", l.POItemID))
			}
			// 先读再判断：只用来给出"还剩几台"的提示。两次收货同时提交时两个都会通过这里，真正挡住的是下面的条件更新
			if it.ReceivedQty+l.Quantity > it.Quantity {
				return apperr.Conflict(fmt.Sprintf("%s 收货数量超过未收数量 %d", it.MaterialName, it.Quantity-it.ReceivedQty))
			}
			ok, err := pos.AddReceived(ctx, l.POItemID, l.Quantity)
			if err != nil {
				return err
			}
			if !ok { // 改到 0 行：刚有另一次收货先提交了，加上这次就超了。返回错误，整个事务回滚
				return apperr.Conflict(fmt.Sprintf("%s 刚有别的收货提交，这次收 %d 会超过订单数量，请刷新后重试", it.MaterialName, l.Quantity))
			}
			it.ReceivedQty += l.Quantity // 改的是 map 里指针指向的那一行，下面判断"收齐没有"要用
			gr.Items = append(gr.Items, model.GRItem{POItemID: l.POItemID, Quantity: l.Quantity})
		}
		if err := pos.CreateGR(ctx, gr); err != nil {
			return err
		}

		st := model.POReceived
		for _, it := range items {
			if it.ReceivedQty < it.Quantity {
				st = model.POPartial
				break
			}
		}
		return pos.UpdatePOStatus(ctx, po.ID, st)
	})
	if err != nil {
		return nil, err
	}
	return gr, nil
}

// ---------- 发票和三单匹配 ----------

type InvoiceLine struct {
	POItemID  uint64
	Quantity  uint32
	UnitPrice decimal.Decimal
}

type CreateInvoiceInput struct {
	InvoiceNo   string
	SupplierID  uint64
	POID        uint64
	InvoiceDate time.Time
	Lines       []InvoiceLine
}

// CreateInvoice 采购员录发票，录完马上三单匹配：
// 通过 → 发票"匹配通过"、累加已开票、全部开满票的订单变"已完成"；
// 不通过 → 发票照样存下来，标"有差异"，原因写进 match_note。
func (s *POService) CreateInvoice(ctx context.Context, by Caller, in CreateInvoiceInput) (*model.Invoice, error) {
	if in.InvoiceNo == "" || len(in.Lines) == 0 {
		return nil, apperr.BadRequest("发票号和明细不能为空")
	}
	var inv *model.Invoice
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		pos := s.pos.WithTx(tx)
		po, err := getPO(ctx, pos, in.POID)
		if err != nil {
			return err
		}
		items := itemMap(po)

		inv = &model.Invoice{
			InvoiceNo: in.InvoiceNo, SupplierID: in.SupplierID, POID: po.ID,
			InvoiceDate: in.InvoiceDate, CreatedBy: by.ID,
		}
		for _, l := range in.Lines {
			amount := l.UnitPrice.Mul(decimal.NewFromInt(int64(l.Quantity)))
			inv.Items = append(inv.Items, model.InvoiceItem{POItemID: l.POItemID, Quantity: l.Quantity, UnitPrice: l.UnitPrice, Amount: amount})
			inv.TotalAmount = inv.TotalAmount.Add(amount)
		}

		diffs := threeWayMatch(po, items, inv)
		if len(diffs) == 0 {
			inv.MatchStatus = model.MatchPassed
		} else {
			inv.MatchStatus = model.MatchFailed
			inv.MatchNote = strings.Join(diffs, "；")
		}
		if err := pos.CreateInvoice(ctx, inv); err != nil {
			if isDuplicate(err) {
				return apperr.Conflict("这张发票已经录过（同一供应商的同一发票号）") // uk_supplier_invoice 兜底
			}
			return err
		}
		if inv.MatchStatus != model.MatchPassed {
			return nil // 有差异：发票存下来，订单不动
		}

		for _, l := range in.Lines {
			if err := pos.AddInvoiced(ctx, l.POItemID, l.Quantity); err != nil {
				return err
			}
			items[l.POItemID].InvoicedQty += l.Quantity
		}
		for _, it := range items {
			if it.InvoicedQty < it.Quantity {
				return nil // 还有没开票的（比如显示器还有 8 台没到），订单保持原状态
			}
		}
		return pos.UpdatePOStatus(ctx, po.ID, model.POCompleted)
	})
	if err != nil {
		return nil, err
	}
	return inv, nil
}

// threeWayMatch 对订单、收货（已收数量）、发票三方核对（design.md 第 5 节），返回差异列表，空表示通过。
// 不读写数据库，只做比较，所以单独拿出来，好写测试。
func threeWayMatch(po *model.PurchaseOrder, items map[uint64]*model.POItem, inv *model.Invoice) []string {
	var diffs []string
	if inv.SupplierID != po.SupplierID {
		diffs = append(diffs, "发票供应商和订单供应商不一致")
	}
	for _, l := range inv.Items {
		it, found := items[l.POItemID]
		if !found {
			diffs = append(diffs, fmt.Sprintf("订单行 %d 不属于这张订单", l.POItemID))
			continue
		}
		// 收到了才能开票，开过的不能再开：可开票 = 已收 − 已开票
		if can := it.ReceivedQty - it.InvoicedQty; l.Quantity > can {
			diffs = append(diffs, fmt.Sprintf("%s 发票数量 %d > 可开票数量 %d", it.MaterialName, l.Quantity, can))
		}
		if !l.UnitPrice.Equal(it.UnitPrice) {
			diffs = append(diffs, fmt.Sprintf("%s 发票单价 %s ≠ 订单单价 %s", it.MaterialName, l.UnitPrice, it.UnitPrice))
		}
	}
	return diffs
}

// ---------- 小工具 ----------

func getPO(ctx context.Context, pos *repository.PORepository, id uint64) (*model.PurchaseOrder, error) {
	po, err := pos.GetPO(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperr.ErrNotFound
	}
	return po, err
}

// itemMap 订单行 id → 订单行指针。存指针，改 map 里的值就是改 po.Items 里那一行。
func itemMap(po *model.PurchaseOrder) map[uint64]*model.POItem {
	m := make(map[uint64]*model.POItem, len(po.Items))
	for i := range po.Items {
		m[po.Items[i].ID] = &po.Items[i]
	}
	return m
}

// isDuplicate 判断是不是 MySQL 的唯一键冲突（错误号 1062）。
func isDuplicate(err error) bool {
	var me *mysqldrv.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}
