package service

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/apperr"
	"procurement/internal/auth"
	"procurement/internal/model"
	"procurement/internal/repository"
)

// Caller 是"谁在调"：handler 从 Auth 存进 c 的值里取出来传进来，service 不认识 gin。
type Caller struct {
	ID    uint64
	Role  model.Role
	Level int8 // 审批级别，只有审批人有
}

// Viewer 转成 repository 的数据权限参数。
func (c Caller) Viewer() repository.Viewer {
	return repository.Viewer{UID: c.ID, Role: c.Role, Level: c.Level}
}

type PRService struct {
	db         *gorm.DB // 只用来开事务
	prs        *repository.PRRepository
	materials  *repository.MaterialRepository
	quotes     *repository.QuoteRepository // 6-1：预估单价取各家报价的均价
	onApproved ApprovedHook
}

// ApprovedHook 是"整张申请批准以后要做的事"（4-8）。在审批的事务里调用，tx 就是这个事务：
// 它返回错误，审批就跟着回滚。
type ApprovedHook func(ctx context.Context, tx *gorm.DB, pr *model.PurchaseRequest) error

// SetOnApproved 设置批准以后要做的事；不设就什么也不做。
func (s *PRService) SetOnApproved(h ApprovedHook) { s.onApproved = h }

func NewPRService(db *gorm.DB, prs *repository.PRRepository, materials *repository.MaterialRepository, quotes *repository.QuoteRepository) *PRService {
	return &PRService{db: db, prs: prs, materials: materials, quotes: quotes}
}

// CreatePRInput 是建申请要的数据。申请人不选供应商（design.md 1.1）。
type CreatePRInput struct {
	Title  string
	Reason string
	Items  []CreatePRItem
}

type CreatePRItem struct {
	MaterialID uint64
	Quantity   uint32
	EstPrice   *decimal.Decimal // 6-1 起不再使用：预估单价由系统按各家报价均价算，申请人不能改（传了也忽略）
}

// Create 新建草稿：校验明细 → 算每行金额和总额 → 单头加明细一起插入。
func (s *PRService) Create(ctx context.Context, by Caller, in CreatePRInput) (*model.PurchaseRequest, error) {
	items, total, err := s.buildItems(ctx, in)
	if err != nil {
		return nil, err
	}
	pr := &model.PurchaseRequest{
		PRNo:        genNo("PR"),
		Title:       in.Title,
		Reason:      in.Reason,
		RequesterID: by.ID,
		Status:      model.PRDraft,
		TotalAmount: total,
		Items:       items,
	}
	if err := s.prs.Create(ctx, pr); err != nil {
		return nil, err
	}
	return pr, nil
}

// Preview 只算不存（6-2 助手起草申请用）：和 Create 走同一段校验和算价，但不写库。
// 权限也照 Create：没有建申请权限的角色（审批人、采购员……）起草不了。
func (s *PRService) Preview(ctx context.Context, by Caller, in CreatePRInput) ([]model.PRItem, decimal.Decimal, error) {
	if !auth.Has(by.Role, auth.PermPRCreate) {
		return nil, decimal.Zero, apperr.Forbidden("你的角色不能发起采购申请")
	}
	return s.buildItems(ctx, in)
}

// buildItems 新建和修改共用：校验明细（物料启用、数量 > 0、不重复），算每行金额和总额。
func (s *PRService) buildItems(ctx context.Context, in CreatePRInput) ([]model.PRItem, decimal.Decimal, error) {
	if in.Title == "" || len(in.Items) == 0 {
		return nil, decimal.Zero, apperr.BadRequest("标题和明细不能为空")
	}
	ids := make([]uint64, 0, len(in.Items))
	for _, it := range in.Items {
		ids = append(ids, it.MaterialID)
	}
	mats, err := s.materials.GetByIDs(ctx, ids)
	if err != nil {
		return nil, decimal.Zero, err
	}
	// 6-1：预估单价 = 启用供应商有效报价的均价。没有任何报价的物料不能申请：批下来也没人能供货，采购员下不了单。
	// 由后端算、不收前端传的价格：申请金额决定审几级，不能让人把单价填低来少审一级
	quotes, err := s.quotes.ActiveFor(ctx, ids)
	if err != nil {
		return nil, decimal.Zero, err
	}
	byMat := map[uint64][]model.Quote{}
	for _, q := range quotes {
		byMat[q.MaterialID] = append(byMat[q.MaterialID], q)
	}
	var items []model.PRItem
	total := decimal.Zero
	seen := map[uint64]bool{}
	for _, it := range in.Items {
		m, found := mats[it.MaterialID]
		if !found || m.Status != model.MaterialActive {
			return nil, decimal.Zero, apperr.BadRequest(fmt.Sprintf("物料 %d 不存在或已停用", it.MaterialID))
		}
		if it.Quantity == 0 {
			return nil, decimal.Zero, apperr.BadRequest("数量必须大于 0")
		}
		if seen[it.MaterialID] {
			return nil, decimal.Zero, apperr.BadRequest(fmt.Sprintf("物料 %d 重复", it.MaterialID)) // 表上还有 uk_pr_material 兜底
		}
		seen[it.MaterialID] = true

		price, ok := avgPrice(byMat[it.MaterialID])
		if !ok {
			return nil, decimal.Zero, apperr.BadRequest(fmt.Sprintf("%s 还没有供应商报价，暂时不能申请", m.Name))
		}
		amount := price.Mul(decimal.NewFromInt(int64(it.Quantity))) // decimal 不能用 * 号，要调 Mul
		items = append(items, model.PRItem{MaterialID: it.MaterialID, Quantity: it.Quantity, EstPrice: price, Amount: amount, MaterialName: m.Name})
		total = total.Add(amount)
	}
	return items, total, nil
}

// Update 修改申请（6-1）：只能改自己的；草稿直接改，被驳回的改完回到草稿，再提交走一遍审批。
// 单头和明细在同一个事务里改，单头带乐观锁。
func (s *PRService) Update(ctx context.Context, by Caller, prID uint64, in CreatePRInput) error {
	items, total, err := s.buildItems(ctx, in)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs := s.prs.WithTx(tx)
		pr, err := getPR(ctx, prs, prID)
		if err != nil {
			return err
		}
		if pr.RequesterID != by.ID {
			return apperr.ErrNotFound
		}
		if pr.Status != model.PRDraft && pr.Status != model.PRRejected {
			return apperr.ErrBadStatus // 审批中、已批准的不能改：要改先撤回
		}
		if err := updateVersioned(ctx, prs, pr, map[string]any{
			"title": in.Title, "reason": in.Reason, "total_amount": total, "status": model.PRDraft, "current_step": 0,
		}); err != nil {
			return err
		}
		return prs.ReplaceItems(ctx, pr.ID, items)
	})
}

// Cancel 撤回（6-1）：草稿、审批中可以撤；还没审的步骤关闭，审批人的待办里就没有它了。
func (s *PRService) Cancel(ctx context.Context, by Caller, prID uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs := s.prs.WithTx(tx)
		pr, err := getPR(ctx, prs, prID)
		if err != nil {
			return err
		}
		if pr.RequesterID != by.ID {
			return apperr.ErrNotFound
		}
		if pr.Status != model.PRDraft && pr.Status != model.PRApproving {
			return apperr.ErrBadStatus // 已批准的不能撤：可能已经在下单了
		}
		// 带 version：张三撤回和李四审批同时发生，只有一个能成功
		if err := updateVersioned(ctx, prs, pr, map[string]any{"status": model.PRCancelled}); err != nil {
			return err
		}
		return prs.CloseOpenApprovals(ctx, pr.ID)
	})
}

// levelsFor 按金额决定审几级（design.md 第 4 节）：≤1 万 1 级；≤5 万 1、2 级；更多 1、2、3 级。
func levelsFor(total decimal.Decimal) []int8 {
	switch {
	case total.LessThanOrEqual(decimal.NewFromInt(10000)):
		return []int8{1}
	case total.LessThanOrEqual(decimal.NewFromInt(50000)):
		return []int8{1, 2}
	default:
		return []int8{1, 2, 3}
	}
}

// Submit 提交：草稿 → 审批中，按金额一次生成全部审批步骤。改单头和插审批记录在同一个事务里。
func (s *PRService) Submit(ctx context.Context, by Caller, prID uint64) error {
	// Transaction：fn 返回 nil 就 COMMIT，返回 error（或 panic）就 ROLLBACK
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs := s.prs.WithTx(tx)
		pr, err := getPR(ctx, prs, prID)
		if err != nil {
			return err
		}
		if pr.RequesterID != by.ID {
			return apperr.ErrNotFound // 数据权限：不是你的单，当作不存在（不返回 403，免得泄露这个 id 存在）
		}
		if pr.Status != model.PRDraft {
			return apperr.ErrBadStatus
		}

		// 被驳回后改过再提交（6-1）：旧的审批记录留着当历史，新步骤接着往后编号（uk_pr_step 不冲突）
		base, err := prs.MaxStep(ctx, pr.ID)
		if err != nil {
			return err
		}
		// 先改单头（带 version 条件），抢到了再插审批步骤；没抢到说明同时有另一个提交，直接放弃
		if err := updateVersioned(ctx, prs, pr, map[string]any{
			"status":       model.PRApproving,
			"current_step": base + 1,
			"submitted_at": time.Now(),
		}); err != nil {
			return err
		}
		levels := levelsFor(pr.TotalAmount)
		recs := make([]model.ApprovalRecord, len(levels))
		for i, lv := range levels {
			st := model.ApprovalWaiting
			if i == 0 {
				st = model.ApprovalPending // 第 1 步立刻轮到
			}
			recs[i] = model.ApprovalRecord{PRID: pr.ID, StepNo: base + int8(i+1), RequiredLevel: lv, Status: st}
		}
		return prs.CreateApprovals(ctx, recs)
	})
}

// Approve 审批通过：检查轮到谁 → 改单头（乐观锁）→ 这一步记为通过 → 轮到下一步或整张批准。
//
// 李四和周八（都是 1 级）同时点通过：两个请求都读到 version=1、第 1 步待审批，检查都能过；
// 但改单头时带了 "AND version = 1"，只有先执行的那个改到 1 行，后一个改到 0 行 → 回滚，返回 409。
func (s *PRService) Approve(ctx context.Context, by Caller, prID uint64, comment string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs := s.prs.WithTx(tx)
		pr, rec, err := s.currentStep(ctx, prs, by, prID)
		if err != nil {
			return err
		}
		maxStep, err := prs.MaxStep(ctx, pr.ID) // 6-1：重新提交过的单步骤号不从 1 开始，用最大步骤号判断"最后一步"
		if err != nil {
			return err
		}
		cols := map[string]any{}
		last := pr.CurrentStep == maxStep
		if last {
			cols["status"] = model.PRApproved // 最后一步通过：整张申请批准
		} else {
			cols["current_step"] = pr.CurrentStep + 1
		}
		// 先抢单头：抢到了，这张单在本事务提交前别人都改不了（行锁），后面的写才安全
		if err := updateVersioned(ctx, prs, pr, cols); err != nil {
			return err
		}

		if err := prs.UpdateApproval(ctx, rec.ID, map[string]any{
			"status": model.ApprovalPassed, "approver_id": by.ID, "comment": comment, "acted_at": time.Now(),
		}); err != nil {
			return err
		}
		if last {
			if s.onApproved != nil {
				return s.onApproved(ctx, tx, pr)
			}
			return nil
		}
		return prs.SetApprovalStatus(ctx, pr.ID, pr.CurrentStep+1, model.ApprovalPending)
	})
}

// Reject 驳回：这一步记为驳回，后面的步骤关闭，申请变成已驳回。
func (s *PRService) Reject(ctx context.Context, by Caller, prID uint64, comment string) error {
	if comment == "" {
		return apperr.BadRequest("驳回必须填写意见")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs := s.prs.WithTx(tx)
		pr, rec, err := s.currentStep(ctx, prs, by, prID)
		if err != nil {
			return err
		}
		// 和审批一样先抢单头：李四点通过、周八点驳回同时发生时，只有一个能成功
		if err := updateVersioned(ctx, prs, pr, map[string]any{"status": model.PRRejected}); err != nil {
			return err
		}
		if err := prs.UpdateApproval(ctx, rec.ID, map[string]any{
			"status": model.ApprovalRejected, "approver_id": by.ID, "comment": comment, "acted_at": time.Now(),
		}); err != nil {
			return err
		}
		return prs.CloseLaterApprovals(ctx, pr.ID, pr.CurrentStep)
	})
}

// updateVersioned 带乐观锁改单头：改到 0 行说明读完以后被别人改过，返回 409，事务回滚。
func updateVersioned(ctx context.Context, prs *repository.PRRepository, pr *model.PurchaseRequest, cols map[string]any) error {
	n, err := prs.UpdateVersioned(ctx, pr.ID, pr.Version, cols)
	if err != nil {
		return err
	}
	if n == 0 {
		return apperr.ErrConcurrent
	}
	return nil
}

// currentStep 审批和驳回共用的检查：单子在审批中、当前这一步待审批、我的级别等于这一步要求的级别。
func (s *PRService) currentStep(ctx context.Context, prs *repository.PRRepository, by Caller, prID uint64) (*model.PurchaseRequest, *model.ApprovalRecord, error) {
	pr, err := getPR(ctx, prs, prID)
	if err != nil {
		return nil, nil, err
	}
	if pr.Status != model.PRApproving {
		return nil, nil, apperr.ErrBadStatus // 已经批完、被驳回、还是草稿：409
	}
	rec, err := prs.GetApproval(ctx, pr.ID, pr.CurrentStep)
	if err != nil {
		return nil, nil, err
	}
	if rec.Status != model.ApprovalPending {
		return nil, nil, apperr.ErrBadStatus
	}
	if rec.RequiredLevel != by.Level {
		return nil, nil, apperr.ErrWrongLevel // 王五（2 级）想审第 1 步：403
	}
	return pr, rec, nil
}

// Get 详情：单头 + 明细 + 审批记录。数据权限拼进查询条件（repository.VisibleTo）：
// 看不到的单和不存在的单一样返回 404，不让人靠 403/404 的区别猜出哪些 id 存在。
func (s *PRService) Get(ctx context.Context, by Caller, prID uint64) (*model.PurchaseRequest, error) {
	pr, err := s.prs.GetDetailFor(ctx, prID, by.Viewer())
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperr.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.fillNames(ctx, []*model.PurchaseRequest{pr}); err != nil {
		return nil, err
	}
	return pr, s.fillOrders(ctx, by, pr)
}

// fillOrders 批准以后申请就有了订单（先是一张待下单；采购员下单时按供应商拆成几张）：
// 详情里带上每张订单的单号、状态、采购员，以及每个物料下单了多少、收了多少（申请人按物料收货用）。
// 供应商名字只给采购员、管理员（申请人看不到供应商信息）。
func (s *PRService) fillOrders(ctx context.Context, by Caller, pr *model.PurchaseRequest) error {
	if pr.Status != model.PRApproved && pr.Status != model.PROrdered {
		return nil
	}
	var briefs []model.POBrief
	if err := s.db.WithContext(ctx).Table("purchase_order").Select("id, po_no, status, supplier_id, buyer_id").
		Where("pr_id = ?", pr.ID).Order("id").Scan(&briefs).Error; err != nil {
		return err
	}
	if len(briefs) == 0 {
		return nil // 刚批准，待下单还没生成（消费者异步生成）
	}
	var uids, sids, poIDs []uint64
	for _, b := range briefs {
		uids = append(uids, b.BuyerID)
		sids = append(sids, b.SupplierID)
		if b.Status != int8(model.POPending) {
			poIDs = append(poIDs, b.ID)
		}
	}
	names, err := repository.Names(ctx, s.db, uids)
	if err != nil {
		return err
	}
	sups := map[uint64]string{}
	if auth.SeesSuppliers(by.Role) {
		var rows []model.Supplier
		if err := s.db.WithContext(ctx).Select("id, name").Where("id IN ?", sids).Find(&rows).Error; err != nil {
			return err
		}
		for _, x := range rows {
			sups[x.ID] = x.Name
		}
	}
	for i := range briefs {
		briefs[i].BuyerName = names[briefs[i].BuyerID]
		briefs[i].SupplierName = sups[briefs[i].SupplierID]
	}
	pr.Orders = briefs

	// 每个物料：下单数量、已收数量（一个物料只会在一张订单里）
	if len(poIDs) > 0 {
		var rows []struct {
			MaterialID  uint64
			Quantity    uint32
			ShippedQty  uint32
			ReceivedQty uint32
		}
		if err := s.db.WithContext(ctx).Table("po_item").Select("material_id, quantity, shipped_qty, received_qty").
			Where("po_id IN ?", poIDs).Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			for i := range pr.Items {
				if pr.Items[i].MaterialID == r.MaterialID {
					pr.Items[i].OrderedQty += r.Quantity
					pr.Items[i].ShippedQty += r.ShippedQty
					pr.Items[i].ReceivedQty += r.ReceivedQty
				}
			}
		}
	}
	return nil
}

// List 申请列表：每个角色看到的范围由 VisibleTo 决定（申请人 = 我的申请）。
func (s *PRService) List(ctx context.Context, by Caller, page, size int) ([]model.PurchaseRequest, int64, error) {
	list, total, err := s.prs.List(ctx, by.Viewer(), page, size)
	if err != nil {
		return nil, 0, err
	}
	return list, total, s.fillNames(ctx, ptrs(list))
}

// Todo 待我审批。
func (s *PRService) Todo(ctx context.Context, by Caller, page, size int) ([]model.PurchaseRequest, int64, error) {
	list, total, err := s.prs.ListTodo(ctx, by.Level, page, size)
	if err != nil {
		return nil, 0, err
	}
	return list, total, s.fillNames(ctx, ptrs(list))
}

// Done 我已审批。只看本人批过的，同级别的别人批的不算。
func (s *PRService) Done(ctx context.Context, by Caller, page, size int) ([]repository.DoneRow, int64, error) {
	return s.prs.ListDone(ctx, by.ID, page, size)
}

// fillNames 给页面补上申请人、审批人、物料的名字（6-1）：先收集所有 id，各用一条 IN 查询查出来，不逐行查。
func (s *PRService) fillNames(ctx context.Context, prs []*model.PurchaseRequest) error {
	var uids, mids []uint64
	for _, pr := range prs {
		uids = append(uids, pr.RequesterID)
		for _, a := range pr.Approvals {
			if a.ApproverID != nil {
				uids = append(uids, *a.ApproverID)
			}
		}
		for _, it := range pr.Items {
			mids = append(mids, it.MaterialID)
		}
	}
	names, err := repository.Names(ctx, s.db, uids)
	if err != nil {
		return err
	}
	mats := map[uint64]model.Material{}
	if len(mids) > 0 {
		if mats, err = s.materials.GetByIDs(ctx, mids); err != nil {
			return err
		}
	}
	for _, pr := range prs {
		pr.RequesterName = names[pr.RequesterID]
		for i := range pr.Approvals {
			if id := pr.Approvals[i].ApproverID; id != nil {
				pr.Approvals[i].ApproverName = names[*id]
			}
		}
		for i := range pr.Items {
			pr.Items[i].MaterialName = mats[pr.Items[i].MaterialID].Name
		}
	}
	return nil
}

// ptrs 切片里每个元素的地址，fillNames 改的就是切片里那一个，不是副本。
func ptrs[T any](list []T) []*T {
	out := make([]*T, len(list))
	for i := range list {
		out[i] = &list[i]
	}
	return out
}

// getPR 查单头，查不到转成 404。
func getPR(ctx context.Context, prs *repository.PRRepository, id uint64) (*model.PurchaseRequest, error) {
	pr, err := prs.Get(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperr.ErrNotFound
	}
	return pr, err
}

// genNo 生成单号：前缀 + 年月日时分秒 + 4 位随机数，如 PR202611251530120427。
// 骨架够用；同一秒内有极小概率重复，表上有唯一索引兜底（插入会报错），4-x 再换成可靠的发号方式。
func genNo(prefix string) string {
	return fmt.Sprintf("%s%s%04d", prefix, time.Now().Format("20060102150405"), rand.IntN(10000))
}
