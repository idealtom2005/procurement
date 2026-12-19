package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	quotes    *repository.QuoteRepository // 6-1：下单时成交价 = 选定供应商的报价
}

func NewPOService(db *gorm.DB, prs *repository.PRRepository, pos *repository.PORepository,
	materials *repository.MaterialRepository, suppliers *repository.SupplierRepository, quotes *repository.QuoteRepository) *POService {
	return &POService{db: db, prs: prs, pos: pos, materials: materials, suppliers: suppliers, quotes: quotes}
}

// ---------- 下单 ----------

// CreatePOInput 下单（6-1）：采购员给申请里的每个物料选一家供应商，成交价就是这家的报价（不谈价）；
// 没选这个物料当前最低的报价，要写理由。
type CreatePOInput struct {
	PRID  uint64
	Lines []OrderLine
}

type OrderLine struct {
	MaterialID uint64
	SupplierID uint64
	Reason     string // 没选最低报价的理由
}

// orderLine 校验后的一行：物料、供应商、成交价、理由。
type orderLine struct {
	materialID, supplierID uint64
	price                  decimal.Decimal
	reason                 string
}

// GeneratePending 申请批准以后"生成待下单"（4-8）：抄申请明细建一张待下单的订单，供应商、价格留给陈七填。
// tx 传审批的事务就和审批一起提交、一起回滚；传 nil 就自己用一条连接（消费者那样）。
//
// 同一张申请来第二次（重复调用、重复消息）：插入撞 uk_pr_id，说明已经生成过，当成功返回 nil。
//
// 6-1：一张申请可以按供应商拆成几张订单，唯一索引从 (pr_id) 放宽成 (pr_id, supplier_id)，
// 挡不住"采购员已经直接下了单、消费者才来生成待下单"（两者 supplier_id 不同，不冲突），会多出一张孤儿待下单。
// 所以先锁住申请这一行再判断：和 CreatePO 抢同一把锁，谁先拿到谁先做，后来的看到的是对方提交后的状态。
func (s *POService) GeneratePending(ctx context.Context, tx *gorm.DB, prID uint64) error {
	if tx == nil { // 消费者调用：自己开事务（锁只在事务里有效）
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return s.GeneratePending(ctx, tx, prID) })
	}
	prs, pos := s.prs.WithTx(tx), s.pos.WithTx(tx)
	pr, err := prs.GetDetailForUpdate(ctx, prID)
	if err != nil {
		return err
	}
	if pr.Status != model.PRApproved {
		return nil // 已经下过单、已撤回：不用生成
	}
	ids := make([]uint64, 0, len(pr.Items))
	for _, it := range pr.Items {
		ids = append(ids, it.MaterialID)
	}
	mats, err := s.materials.GetByIDs(ctx, ids)
	if err != nil {
		return err
	}
	po := &model.PurchaseOrder{PONo: genNo("PO"), PRID: pr.ID, Status: model.POPending}
	for _, it := range pr.Items {
		m := mats[it.MaterialID]
		po.Items = append(po.Items, model.POItem{
			MaterialID: m.ID, MaterialName: m.Name, Spec: m.Spec, Unit: m.Unit, Quantity: it.Quantity, // 快照
		})
	}
	if err := pos.CreatePO(ctx, po); err != nil {
		if isDuplicate(err) {
			slog.InfoContext(ctx, "这张申请已经有订单，跳过", "pr_id", prID)
			return nil
		}
		return err
	}
	slog.InfoContext(ctx, "生成待下单", "pr_id", prID, "po_no", po.PONo)
	return nil
}

// CreatePO 下单（6-1 改）：按物料选供应商 → 按供应商拆成几张订单，申请改成"已下单"，在同一个事务里。
//   - 有待下单（4-8 消费者生成的）：它变成第一家供应商的订单（留下这家的物料），其他供应商各建一张新订单；
//   - 还没有待下单：每家供应商直接建一张。
//
// 重复下单：第二次进来申请已经是"已下单" → 409；两个请求同时进来，改申请时带 version，只有一个成功。
func (s *POService) CreatePO(ctx context.Context, by Caller, in CreatePOInput) ([]model.PurchaseOrder, error) {
	var orders []model.PurchaseOrder
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs, pos := s.prs.WithTx(tx), s.pos.WithTx(tx)
		// 锁住申请这一行：和"生成待下单"的消费者排队（见 GeneratePending），也让两个采购员同时下单时后到的直接等着、再看到"已下单"
		pr, err := prs.GetDetailForUpdate(ctx, in.PRID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperr.ErrNotFound
		}
		if err != nil {
			return err
		}
		if pr.Status != model.PRApproved {
			return apperr.ErrBadStatus // 没批完、已经下过单：409
		}
		lines, err := s.checkLines(ctx, tx, pr, in.Lines)
		if err != nil {
			return err
		}

		// 按供应商分组，组的顺序按申请明细的顺序（结果稳定，好测）
		var order []uint64
		groups := map[uint64][]orderLine{}
		for _, l := range lines {
			if _, seen := groups[l.supplierID]; !seen {
				order = append(order, l.supplierID)
			}
			groups[l.supplierID] = append(groups[l.supplierID], l)
		}

		pending, err := pos.GetPendingByPRID(ctx, pr.ID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		snap, err := s.snapshots(ctx, pr, pending)
		if err != nil {
			return err
		}
		for i, sid := range order {
			var po *model.PurchaseOrder
			if i == 0 && pending != nil {
				po, err = confirmPending(ctx, pos, pending, by, sid, groups[sid])
			} else {
				po, err = createOrder(ctx, pos, pr.ID, by, sid, groups[sid], snap)
			}
			if err != nil {
				return err
			}
			orders = append(orders, *po)
		}
		// 带 version 改申请：两个采购员同时下同一张，后到的改到 0 行 → 409，整个事务回滚
		return updateVersioned(ctx, prs, pr, map[string]any{"status": model.PROrdered})
	})
	if err != nil {
		return nil, err
	}
	return orders, nil
}

// checkLines 每个物料都要选一家；这家必须启用、对这个物料有有效报价；成交价 = 报价；
// 不是这个物料当前最低的报价，必须写理由。报价在事务里读，读到的就是下单这一刻的价格。
func (s *POService) checkLines(ctx context.Context, tx *gorm.DB, pr *model.PurchaseRequest, in []OrderLine) ([]orderLine, error) {
	ids := make([]uint64, 0, len(pr.Items))
	for _, it := range pr.Items {
		ids = append(ids, it.MaterialID)
	}
	quotes, err := s.quotes.WithTx(tx).ActiveFor(ctx, ids)
	if err != nil {
		return nil, err
	}
	type key struct{ m, s uint64 }
	price := map[key]decimal.Decimal{}
	minPrice := map[uint64]decimal.Decimal{}
	for _, q := range quotes {
		price[key{q.MaterialID, q.SupplierID}] = q.Price
		if mp, ok := minPrice[q.MaterialID]; !ok || q.Price.LessThan(mp) {
			minPrice[q.MaterialID] = q.Price
		}
	}
	chosen := map[uint64]OrderLine{}
	for _, l := range in {
		chosen[l.MaterialID] = l
	}
	mats, err := s.materials.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	var out []orderLine
	for _, it := range pr.Items {
		name := mats[it.MaterialID].Name
		l, ok := chosen[it.MaterialID]
		if !ok || l.SupplierID == 0 {
			return nil, apperr.BadRequest(fmt.Sprintf("%s 没有选供应商", name))
		}
		p, ok := price[key{it.MaterialID, l.SupplierID}]
		if !ok {
			return nil, apperr.BadRequest(fmt.Sprintf("%s：这家供应商没有有效报价，或者供应商未启用", name))
		}
		reason := strings.TrimSpace(l.Reason)
		if p.GreaterThan(minPrice[it.MaterialID]) && reason == "" {
			return nil, apperr.BadRequest(fmt.Sprintf("%s 没选最低报价（最低 %s，选的 %s），请写理由", name, minPrice[it.MaterialID], p))
		}
		if p.Equal(minPrice[it.MaterialID]) {
			reason = "" // 选的就是最低价，不用理由
		}
		if len([]rune(reason)) > 200 {
			return nil, apperr.BadRequest("理由最多 200 字")
		}
		out = append(out, orderLine{materialID: it.MaterialID, supplierID: l.SupplierID, price: p, reason: reason})
	}
	return out, nil
}

// snapshots 下单时抄的物料快照（名称、规格、单位、数量）：有待下单就用它抄好的，没有就按申请明细现查物料。
func (s *POService) snapshots(ctx context.Context, pr *model.PurchaseRequest, pending *model.PurchaseOrder) (map[uint64]model.POItem, error) {
	snap := map[uint64]model.POItem{}
	if pending != nil {
		for _, it := range pending.Items {
			snap[it.MaterialID] = model.POItem{MaterialID: it.MaterialID, MaterialName: it.MaterialName, Spec: it.Spec, Unit: it.Unit, Quantity: it.Quantity}
		}
		return snap, nil
	}
	ids := make([]uint64, 0, len(pr.Items))
	for _, it := range pr.Items {
		ids = append(ids, it.MaterialID)
	}
	mats, err := s.materials.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, it := range pr.Items {
		m := mats[it.MaterialID]
		snap[it.MaterialID] = model.POItem{MaterialID: m.ID, MaterialName: m.Name, Spec: m.Spec, Unit: m.Unit, Quantity: it.Quantity}
	}
	return snap, nil
}

// confirmPending 待下单变成第一家供应商的订单：这家的物料填上价格，别家的物料从这张单里删掉（它们去新订单），
// 待下单 → 待收货（条件更新 WHERE status = 待下单，两个人同时确认只有一个成功）。
func confirmPending(ctx context.Context, pos *repository.PORepository, po *model.PurchaseOrder,
	by Caller, supplierID uint64, lines []orderLine) (*model.PurchaseOrder, error) {
	if po.Status != model.POPending {
		return nil, apperr.Conflict("这张申请已经下过单")
	}
	mine := map[uint64]orderLine{}
	for _, l := range lines {
		mine[l.materialID] = l
	}
	var kept []model.POItem
	var drop []uint64
	po.TotalAmount = decimal.Zero
	for _, it := range po.Items {
		l, ok := mine[it.MaterialID]
		if !ok {
			drop = append(drop, it.ID)
			continue
		}
		it.UnitPrice, it.PriceReason = l.price, l.reason
		it.Amount = l.price.Mul(decimal.NewFromInt(int64(it.Quantity)))
		po.TotalAmount = po.TotalAmount.Add(it.Amount)
		if err := pos.SetItemPrice(ctx, it.ID, it.UnitPrice, it.Amount, it.PriceReason); err != nil {
			return nil, err
		}
		kept = append(kept, it)
	}
	if err := pos.DeleteItems(ctx, drop); err != nil {
		return nil, err
	}
	ok, err := pos.ConfirmPending(ctx, po.ID, map[string]any{
		"supplier_id": supplierID, "buyer_id": by.ID, "total_amount": po.TotalAmount, "status": model.POWaiting,
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperr.Conflict("这张申请已经下过单")
	}
	po.Items, po.SupplierID, po.BuyerID, po.Status = kept, supplierID, by.ID, model.POWaiting
	return po, nil
}

// createOrder 给一家供应商建一张订单：抄快照，成交价 = 报价。同一张申请同一家供应商第二张会撞 uk_pr_supplier。
func createOrder(ctx context.Context, pos *repository.PORepository, prID uint64, by Caller, supplierID uint64,
	lines []orderLine, snap map[uint64]model.POItem) (*model.PurchaseOrder, error) {
	po := &model.PurchaseOrder{PONo: genNo("PO"), PRID: prID, SupplierID: supplierID, BuyerID: by.ID, Status: model.POWaiting}
	for _, l := range lines {
		it := snap[l.materialID]
		it.UnitPrice, it.PriceReason = l.price, l.reason
		it.Amount = l.price.Mul(decimal.NewFromInt(int64(it.Quantity)))
		po.Items = append(po.Items, it)
		po.TotalAmount = po.TotalAmount.Add(it.Amount)
	}
	if err := pos.CreatePO(ctx, po); err != nil {
		if isDuplicate(err) {
			return nil, apperr.Conflict("这张申请已经下过单") // uk_pr_supplier 兜底
		}
		return nil, err
	}
	return po, nil
}

// GetPO 订单详情（含明细、收货单、发票）。申请人只能看自己申请的订单。
func (s *POService) GetPO(ctx context.Context, by Caller, id uint64) (*model.PurchaseOrder, error) {
	po, err := s.pos.GetPOFull(ctx, id)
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
	if by.Role == model.RoleSupplier { // 6-1：供应商只能看发给自己家的
		sid, err := supplierOf(ctx, s.db, by)
		if err != nil {
			return nil, err
		}
		if po.SupplierID != sid {
			return nil, apperr.ErrNotFound
		}
	}
	return po, s.fillPO(ctx, []*model.PurchaseOrder{po})
}

// supplierOf 供应商账号属于哪家。每次查库，不放进 token：管理员把账号改到别家，马上生效。
func supplierOf(ctx context.Context, db *gorm.DB, by Caller) (uint64, error) {
	var sid *uint64
	if err := db.WithContext(ctx).Table("user").Select("supplier_id").Where("id = ?", by.ID).Scan(&sid).Error; err != nil {
		return 0, err
	}
	if sid == nil || *sid == 0 {
		return 0, apperr.Forbidden("这个账号没有绑定供应商")
	}
	return *sid, nil
}

// ---------- 发货（6-1） ----------

// Ship 供应商按物料分批发货：检查是自己家的订单 → 每行条件更新已发数量（不能超过订购）→ 插发货单，在一个事务里。
// 发货不改订单状态：订单状态跟着收货走，每行"待发多少"由 订购 − 已发 算出来。
func (s *POService) Ship(ctx context.Context, by Caller, poID uint64, lines []ReceiveLine) (*model.Shipment, error) {
	sid, err := supplierOf(ctx, s.db, by)
	if err != nil {
		return nil, err
	}
	var sh *model.Shipment
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		pos := s.pos.WithTx(tx)
		po, err := getPO(ctx, pos, poID)
		if err != nil {
			return err
		}
		if po.SupplierID != sid {
			return apperr.ErrNotFound // 别家的订单当作不存在
		}
		if po.Status != model.POWaiting && po.Status != model.POPartial {
			return apperr.ErrBadStatus
		}
		items := itemMap(po)
		sh = &model.Shipment{ShipNo: genNo("SH"), POID: po.ID, ShipperID: by.ID, ShippedAt: time.Now()}
		for _, l := range lines {
			if l.Quantity == 0 {
				continue
			}
			it, found := items[l.POItemID]
			if !found {
				return apperr.BadRequest(fmt.Sprintf("订单行 %d 不属于这张订单", l.POItemID))
			}
			ok, err := pos.AddShipped(ctx, l.POItemID, l.Quantity)
			if err != nil {
				return err
			}
			if !ok {
				return apperr.Conflict(fmt.Sprintf("%s 发货数量超过待发数量 %d", it.MaterialName, it.Quantity-it.ShippedQty))
			}
			sh.Items = append(sh.Items, model.ShipmentItem{POItemID: l.POItemID, Quantity: l.Quantity})
		}
		if len(sh.Items) == 0 {
			return apperr.BadRequest("发货数量都是 0")
		}
		return pos.CreateShipment(ctx, sh)
	})
	if err != nil {
		return nil, err
	}
	return sh, nil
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
		gr, err = receiveLines(ctx, pos, po, by, lines)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gr, nil
}

// receiveLines 在一张订单上收货：插收货单 → 累加已收（条件更新）→ 更新订单状态。调用方开事务、查好订单、检查过身份。
func receiveLines(ctx context.Context, pos *repository.PORepository, po *model.PurchaseOrder, by Caller, lines []ReceiveLine) (*model.GoodsReceipt, error) {
	if po.Status != model.POWaiting && po.Status != model.POPartial {
		return nil, apperr.ErrBadStatus
	}

	items := itemMap(po)
	gr := &model.GoodsReceipt{GRNo: genNo("GR"), POID: po.ID, ReceiverID: by.ID, ReceivedAt: time.Now()}
	for _, l := range lines {
		it, found := items[l.POItemID]
		if !found || l.Quantity == 0 {
			return nil, apperr.BadRequest(fmt.Sprintf("订单行 %d 不存在或数量为 0", l.POItemID))
		}
		// 先读再判断：只用来给出"还剩几台"的提示。两次收货同时提交时两个都会通过这里，真正挡住的是下面的条件更新
		if it.ReceivedQty+l.Quantity > it.ShippedQty {
			return nil, apperr.Conflict(fmt.Sprintf("%s 收货数量超过已发未收的数量 %d（供应商还没发货的不能收）", it.MaterialName, it.ShippedQty-it.ReceivedQty))
		}
		ok, err := pos.AddReceived(ctx, l.POItemID, l.Quantity)
		if err != nil {
			return nil, err
		}
		if !ok { // 改到 0 行：刚有另一次收货先提交了，加上这次就超了。返回错误，整个事务回滚
			return nil, apperr.Conflict(fmt.Sprintf("%s 刚有别的收货提交，这次收 %d 会超过订单数量，请刷新后重试", it.MaterialName, l.Quantity))
		}
		it.ReceivedQty += l.Quantity // 改的是 map 里指针指向的那一行，下面判断"收齐没有"要用
		gr.Items = append(gr.Items, model.GRItem{POItemID: l.POItemID, Quantity: l.Quantity})
	}
	if err := pos.CreateGR(ctx, gr); err != nil {
		return nil, err
	}

	st := model.POReceived
	for _, it := range items {
		if it.ReceivedQty < it.Quantity {
			st = model.POPartial
			break
		}
	}
	return gr, pos.UpdatePOStatus(ctx, po.ID, st)
}

// MaterialReceipt 申请人按物料收货的一行：哪个物料、这次收了多少。
type MaterialReceipt struct {
	MaterialID uint64
	Quantity   uint32
}

// ReceiveByPR 申请人在申请上按物料确认收货（6-1）：申请人不管货拆成了几张订单、哪家送的，
// 后端按物料找到它所在的订单行，按订单分组，每张订单各记一张收货单。整个在一个事务里，一行超收全部回滚。
func (s *POService) ReceiveByPR(ctx context.Context, by Caller, prID uint64, in []MaterialReceipt) ([]model.GoodsReceipt, error) {
	if len(in) == 0 {
		return nil, apperr.BadRequest("收货明细不能为空")
	}
	var grs []model.GoodsReceipt
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs, pos := s.prs.WithTx(tx), s.pos.WithTx(tx)
		pr, err := getPR(ctx, prs, prID)
		if err != nil {
			return err
		}
		if pr.RequesterID != by.ID {
			return apperr.ErrNotFound // 只能收自己申请的
		}
		orders, err := pos.ListByPR(ctx, pr.ID)
		if err != nil {
			return err
		}
		// 物料 → 它在哪张订单的哪一行（一个物料只会在一张订单里）
		type loc struct{ po, item int }
		where := map[uint64]loc{}
		for i := range orders {
			for j, it := range orders[i].Items {
				where[it.MaterialID] = loc{i, j}
			}
		}
		perPO := map[int][]ReceiveLine{}
		var poOrder []int
		for _, r := range in {
			if r.Quantity == 0 {
				continue
			}
			l, ok := where[r.MaterialID]
			if !ok {
				return apperr.BadRequest(fmt.Sprintf("物料 %d 还没下单，不能收货", r.MaterialID))
			}
			if _, seen := perPO[l.po]; !seen {
				poOrder = append(poOrder, l.po)
			}
			perPO[l.po] = append(perPO[l.po], ReceiveLine{POItemID: orders[l.po].Items[l.item].ID, Quantity: r.Quantity})
		}
		if len(poOrder) == 0 {
			return apperr.BadRequest("收货数量都是 0")
		}
		for _, i := range poOrder {
			gr, err := receiveLines(ctx, pos, &orders[i], by, perPO[i])
			if err != nil {
				return err
			}
			grs = append(grs, *gr)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return grs, nil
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

// CreateInvoice 供应商开发票（6-1 起：不再由采购员录），开完马上三单匹配：
// 发票的供应商就是这个账号的供应商，单价按订单价（不收前端传的），只能给自己家的订单开。
// 通过 → 发票"匹配通过"、累加已开票、全部开满票的订单变"已完成"；
// 不通过 → 发票照样存下来，标"有差异"，原因写进 match_note。
func (s *POService) CreateInvoice(ctx context.Context, by Caller, in CreateInvoiceInput) (*model.Invoice, error) {
	if in.InvoiceNo == "" || len(in.Lines) == 0 {
		return nil, apperr.BadRequest("发票号和明细不能为空")
	}
	sid, err := supplierOf(ctx, s.db, by)
	if err != nil {
		return nil, err
	}
	in.SupplierID = sid
	var inv *model.Invoice
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		pos := s.pos.WithTx(tx)
		po, err := getPO(ctx, pos, in.POID)
		if err != nil {
			return err
		}
		if po.SupplierID != sid {
			return apperr.ErrNotFound
		}
		items := itemMap(po)
		for i := range in.Lines { // 单价锁定为订单价：供应商只填数量
			if it, ok := items[in.Lines[i].POItemID]; ok {
				in.Lines[i].UnitPrice = it.UnitPrice
			}
		}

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
		return applyPassed(ctx, pos, po.ID, items, inv.Items)
	})
	if err != nil {
		return nil, err
	}
	return inv, nil
}

// applyPassed 匹配通过以后：每行累加已开票；订单所有行都开满票就变"已完成"。录发票和重新匹配共用。
func applyPassed(ctx context.Context, pos *repository.PORepository, poID uint64, items map[uint64]*model.POItem, lines []model.InvoiceItem) error {
	for _, l := range lines {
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
	return pos.UpdatePOStatus(ctx, poID, model.POCompleted)
}

// Rematch 重新匹配（6-1）：发票当时"有差异"（比如货还没收齐），补收货以后再对一遍。
// 还有差异就更新差异说明；通过了就和录入时通过一样累加已开票。条件更新保证同一张发票只会通过一次。
func (s *POService) Rematch(ctx context.Context, invoiceID uint64) (*model.Invoice, error) {
	var inv *model.Invoice
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		pos := s.pos.WithTx(tx)
		var err error
		inv, err = pos.GetInvoice(ctx, invoiceID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperr.NotFound("发票不存在")
		}
		if err != nil {
			return err
		}
		if inv.MatchStatus == model.MatchPassed {
			return apperr.Conflict("这张发票已经匹配通过")
		}
		po, err := getPO(ctx, pos, inv.POID)
		if err != nil {
			return err
		}
		items := itemMap(po)
		from := inv.MatchStatus
		if diffs := threeWayMatch(po, items, inv); len(diffs) > 0 {
			inv.MatchNote = strings.Join(diffs, "；")
			_, err := pos.UpdateInvoiceIfStatus(ctx, inv.ID, from, map[string]any{"match_note": inv.MatchNote})
			return err
		}
		ok, err := pos.UpdateInvoiceIfStatus(ctx, inv.ID, from, map[string]any{"match_status": model.MatchPassed, "match_note": ""})
		if err != nil {
			return err
		}
		if !ok {
			return apperr.ErrConcurrent // 同时有另一次重新匹配先通过了
		}
		inv.MatchStatus, inv.MatchNote = model.MatchPassed, ""
		return applyPassed(ctx, pos, po.ID, items, inv.Items)
	})
	if err != nil {
		return nil, err
	}
	return inv, nil
}

// GetInvoice 发票详情（6-1）。申请人只能看自己申请的订单的发票，和订单详情一样。
func (s *POService) GetInvoice(ctx context.Context, by Caller, id uint64) (*model.Invoice, error) {
	inv, err := s.pos.GetInvoice(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperr.NotFound("发票不存在")
	}
	if err != nil {
		return nil, err
	}
	if _, err := s.GetPO(ctx, by, inv.POID); err != nil {
		return nil, err // 看不到这张订单，也看不到它的发票
	}
	return inv, nil
}

// ListPO 订单列表（6-1）：申请人只看自己申请的，供应商只看发给自己家的，采购员、管理员、财务看全部；status 为 nil 不过滤。
func (s *POService) ListPO(ctx context.Context, by Caller, status *model.POStatus, todo string, page, size int) ([]model.PurchaseOrder, int64, error) {
	var requester, supplier uint64
	switch by.Role {
	case model.RoleRequester:
		requester = by.ID
	case model.RoleSupplier:
		sid, err := supplierOf(ctx, s.db, by)
		if err != nil {
			return nil, 0, err
		}
		supplier = sid
	}
	list, total, err := s.pos.ListPO(ctx, requester, supplier, status, todo, page, size)
	if err != nil {
		return nil, 0, err
	}
	return list, total, s.fillPO(ctx, ptrs(list))
}

// fillPO 补上供应商名字、申请单号和标题（页面显示用），每种各一条 IN 查询。
func (s *POService) fillPO(ctx context.Context, list []*model.PurchaseOrder) error {
	var sids, prids []uint64
	for _, po := range list {
		sids = append(sids, po.SupplierID)
		prids = append(prids, po.PRID)
	}
	if len(list) == 0 {
		return nil
	}
	var sups []model.Supplier
	if err := s.db.WithContext(ctx).Select("id, name").Where("id IN ?", sids).Find(&sups).Error; err != nil {
		return err
	}
	var prs []model.PurchaseRequest
	if err := s.db.WithContext(ctx).Select("id, pr_no, title, requester_id").Where("id IN ?", prids).Find(&prs).Error; err != nil {
		return err
	}
	sn := map[uint64]string{}
	for _, x := range sups {
		sn[x.ID] = x.Name
	}
	pm := map[uint64]model.PurchaseRequest{}
	for _, x := range prs {
		pm[x.ID] = x
	}
	var bids []uint64
	for _, po := range list {
		bids = append(bids, po.BuyerID)
	}
	buyers, err := repository.Names(ctx, s.db, bids)
	if err != nil {
		return err
	}
	for _, po := range list {
		po.SupplierName = sn[po.SupplierID]
		po.BuyerName = buyers[po.BuyerID]
		po.PRNo, po.PRTitle, po.RequesterID = pm[po.PRID].PRNo, pm[po.PRID].Title, pm[po.PRID].RequesterID
	}
	return nil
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

// ---------- 发票列表、放款（6-1） ----------

// ListInvoices 发票列表：供应商只看自己的，申请人只看自己申请的订单的，其他角色看全部。
func (s *POService) ListInvoices(ctx context.Context, by Caller, f repository.InvoiceFilter, page, size int) ([]repository.InvoiceRow, int64, error) {
	switch by.Role {
	case model.RoleSupplier:
		sid, err := supplierOf(ctx, s.db, by)
		if err != nil {
			return nil, 0, err
		}
		f.SupplierID = sid
	case model.RoleRequester:
		f.RequesterID = by.ID
	}
	return s.pos.ListInvoices(ctx, f, page, size)
}

// Pay 财务放款：只有三单匹配通过、还没付款的发票能放。只是记一笔"谁、什么时候放的"，不真的打钱。
func (s *POService) Pay(ctx context.Context, by Caller, invoiceID uint64) error {
	inv, err := s.pos.GetInvoice(ctx, invoiceID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperr.NotFound("发票不存在")
	}
	if err != nil {
		return err
	}
	if inv.MatchStatus != model.MatchPassed {
		return apperr.Conflict("三单匹配没通过，不能放款")
	}
	ok, err := s.pos.Pay(ctx, invoiceID, by.ID, time.Now())
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Conflict("这张发票已经放过款了")
	}
	return nil
}

// Receivable 待我收货（6-1）：申请人自己所有还没收完的物料。
func (s *POService) Receivable(ctx context.Context, by Caller, page, size int) ([]repository.ReceivableRow, int64, error) {
	return s.pos.ListReceivable(ctx, by.ID, page, size)
}
