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
	db        *gorm.DB // 只用来开事务
	prs       *repository.PRRepository
	materials *repository.MaterialRepository
}

func NewPRService(db *gorm.DB, prs *repository.PRRepository, materials *repository.MaterialRepository) *PRService {
	return &PRService{db: db, prs: prs, materials: materials}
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
	EstPrice   *decimal.Decimal // 不传就用物料参考价；用指针区分"没传"和"传了 0"
}

// Create 新建草稿：校验明细 → 算每行金额和总额 → 单头加明细一起插入。
func (s *PRService) Create(ctx context.Context, by Caller, in CreatePRInput) (*model.PurchaseRequest, error) {
	if in.Title == "" || len(in.Items) == 0 {
		return nil, apperr.BadRequest("标题和明细不能为空")
	}
	ids := make([]uint64, 0, len(in.Items))
	for _, it := range in.Items {
		ids = append(ids, it.MaterialID)
	}
	mats, err := s.materials.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}

	pr := &model.PurchaseRequest{
		PRNo:        genNo("PR"),
		Title:       in.Title,
		Reason:      in.Reason,
		RequesterID: by.ID,
		Status:      model.PRDraft,
	}
	seen := map[uint64]bool{}
	for _, it := range in.Items {
		m, found := mats[it.MaterialID]
		if !found || m.Status != 1 {
			return nil, apperr.BadRequest(fmt.Sprintf("物料 %d 不存在或已停用", it.MaterialID))
		}
		if it.Quantity == 0 {
			return nil, apperr.BadRequest("数量必须大于 0")
		}
		if seen[it.MaterialID] {
			return nil, apperr.BadRequest(fmt.Sprintf("物料 %d 重复", it.MaterialID)) // 表上还有 uk_pr_material 兜底
		}
		seen[it.MaterialID] = true

		price := m.RefPrice
		if it.EstPrice != nil {
			price = *it.EstPrice
		}
		amount := price.Mul(decimal.NewFromInt(int64(it.Quantity))) // decimal 不能用 * 号，要调 Mul
		pr.Items = append(pr.Items, model.PRItem{
			MaterialID: it.MaterialID, Quantity: it.Quantity, EstPrice: price, Amount: amount,
		})
		pr.TotalAmount = pr.TotalAmount.Add(amount)
	}

	if err := s.prs.Create(ctx, pr); err != nil {
		return nil, err
	}
	return pr, nil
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

		levels := levelsFor(pr.TotalAmount)
		recs := make([]model.ApprovalRecord, len(levels))
		for i, lv := range levels {
			st := model.ApprovalWaiting
			if i == 0 {
				st = model.ApprovalPending // 第 1 步立刻轮到
			}
			recs[i] = model.ApprovalRecord{PRID: pr.ID, StepNo: int8(i + 1), RequiredLevel: lv, Status: st}
		}
		if err := prs.CreateApprovals(ctx, recs); err != nil {
			return err
		}
		return prs.Update(ctx, pr.ID, map[string]any{
			"status":       model.PRApproving,
			"current_step": 1,
			"submitted_at": time.Now(),
			"version":      gorm.Expr("version + 1"),
		})
	})
}

// Approve 审批通过：检查轮到谁 → 这一步记为通过 → 最后一步就把申请改成已批准，否则轮到下一步。
//
// 4-3 要解决的问题就在这里：李四和周八（都是 1 级）同时点通过，两个请求都读到"第 1 步待审批"，
// 都会往下走，第 2 步被推进两次。骨架故意不防，4-3 加乐观锁（version）。
func (s *PRService) Approve(ctx context.Context, by Caller, prID uint64, comment string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prs := s.prs.WithTx(tx)
		pr, rec, err := s.currentStep(ctx, prs, by, prID)
		if err != nil {
			return err
		}
		now := time.Now()
		if err := prs.UpdateApproval(ctx, rec.ID, map[string]any{
			"status": model.ApprovalPassed, "approver_id": by.ID, "comment": comment, "acted_at": now,
		}); err != nil {
			return err
		}

		total, err := prs.CountApprovals(ctx, pr.ID)
		if err != nil {
			return err
		}
		cols := map[string]any{"version": gorm.Expr("version + 1")}
		if int64(pr.CurrentStep) == total {
			cols["status"] = model.PRApproved // 最后一步通过：整张申请批准
		} else {
			next := pr.CurrentStep + 1
			if err := prs.SetApprovalStatus(ctx, pr.ID, next, model.ApprovalPending); err != nil {
				return err
			}
			cols["current_step"] = next
		}
		return prs.Update(ctx, pr.ID, cols)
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
		if err := prs.UpdateApproval(ctx, rec.ID, map[string]any{
			"status": model.ApprovalRejected, "approver_id": by.ID, "comment": comment, "acted_at": time.Now(),
		}); err != nil {
			return err
		}
		if err := prs.CloseLaterApprovals(ctx, pr.ID, pr.CurrentStep); err != nil {
			return err
		}
		return prs.Update(ctx, pr.ID, map[string]any{
			"status": model.PRRejected, "version": gorm.Expr("version + 1"),
		})
	})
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
	return pr, nil
}

// Todo 待我审批。
func (s *PRService) Todo(ctx context.Context, by Caller) ([]model.PurchaseRequest, error) {
	return s.prs.ListTodo(ctx, by.Level)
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
