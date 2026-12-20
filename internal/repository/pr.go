package repository

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"procurement/internal/model"
)

// PRRepository：申请单、明细、审批记录的读写。只管"怎么存取"，不判断业务规则。
type PRRepository struct {
	db *gorm.DB
}

func NewPRRepository(db *gorm.DB) *PRRepository { return &PRRepository{db: db} }

// WithTx 返回一个用事务 tx 读写的副本。service 在事务里用它，保证几步写操作一起成功或一起回滚。
func (r *PRRepository) WithTx(tx *gorm.DB) *PRRepository { return &PRRepository{db: tx} }

// Create 插入单头；pr.Items 不为空时 GORM 会接着插入明细，并自动填好每行的 pr_id。
func (r *PRRepository) Create(ctx context.Context, pr *model.PurchaseRequest) error {
	return r.db.WithContext(ctx).Create(pr).Error
}

// Get 只查单头。查不到返回 gorm.ErrRecordNotFound。
func (r *PRRepository) Get(ctx context.Context, id uint64) (*model.PurchaseRequest, error) {
	var pr model.PurchaseRequest
	if err := r.db.WithContext(ctx).First(&pr, id).Error; err != nil {
		return nil, err
	}
	return &pr, nil
}

// Viewer 是"谁在看"：数据权限按它拼查询条件。
type Viewer struct {
	UID   uint64
	Role  model.Role
	Level int8
}

// VisibleTo 返回一段查询条件（GORM 叫 scope）：这个人能看到哪些申请（design.md 2.3）。
// 用法：db.Scopes(VisibleTo(v)).First(...)。看不到的行根本查不出来，和"不存在"是同一个结果。
// 以后做申请列表、AI 助手查数据，套上同一个 scope 就行，规则只写这一处。
func VisibleTo(v Viewer) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		switch v.Role {
		case model.RoleAdmin, model.RoleFinance:
			return db // 全部（财务只读：改单、审批另有权限点挡着）
		case model.RoleRequester:
			return db.Where("purchase_request.requester_id = ?", v.UID)
		case model.RoleApprover:
			// 流转到过我这个级别：有一条要求我这个级别、并且已经轮到过（不是"未轮到"或"已关闭"）的审批记录
			return db.Where(`EXISTS (SELECT 1 FROM approval_record ar
				WHERE ar.pr_id = purchase_request.id AND ar.required_level = ? AND ar.status IN ?)`,
				v.Level, []model.ApprovalStatus{model.ApprovalPending, model.ApprovalPassed, model.ApprovalRejected})
		case model.RoleBuyer:
			return db.Where("purchase_request.status IN ?", []model.PRStatus{model.PRApproved, model.PROrdered})
		default:
			return db.Where("1 = 0") // 不认识的角色什么都看不到：默认拒绝，不是默认放行
		}
	}
}

// GetDetailFor 按数据权限查详情：看不到的单返回 gorm.ErrRecordNotFound，和不存在一样。
func (r *PRRepository) GetDetailFor(ctx context.Context, id uint64, v Viewer) (*model.PurchaseRequest, error) {
	return r.getDetail(ctx, id, VisibleTo(v))
}

// GetDetail 不加数据权限，给已经在 service 里判断过身份的写操作用（比如采购员下单）。
func (r *PRRepository) GetDetail(ctx context.Context, id uint64) (*model.PurchaseRequest, error) {
	return r.getDetail(ctx, id)
}

// GetDetailForUpdate 和 GetDetail 一样，但单头加行锁（SELECT ... FOR UPDATE），要在事务里用：
// 别的事务再锁这一行要等本事务提交（6-1：下单和"生成待下单"的消费者靠它排队，见 POService.CreatePO）。
func (r *PRRepository) GetDetailForUpdate(ctx context.Context, id uint64) (*model.PurchaseRequest, error) {
	return r.getDetail(ctx, id, func(db *gorm.DB) *gorm.DB { return db.Clauses(clause.Locking{Strength: "UPDATE"}) })
}

// getDetail 查单头，再用两条 SQL 查明细和审批记录（Preload：WHERE pr_id IN (...)）。
// scopes ...：可变参数，可以不传，也可以传几个，函数里它就是一个切片。
func (r *PRRepository) getDetail(ctx context.Context, id uint64, scopes ...func(*gorm.DB) *gorm.DB) (*model.PurchaseRequest, error) {
	var pr model.PurchaseRequest
	err := r.db.WithContext(ctx).
		Scopes(scopes...).
		Preload("Items").
		Preload("Approvals", func(db *gorm.DB) *gorm.DB { return db.Order("step_no") }).
		First(&pr, id).Error
	if err != nil {
		return nil, err
	}
	return &pr, nil
}

// Update 按 id 改单头的几列。传 map 而不是结构体：结构体里的零值（比如 current_step=0）GORM 会跳过不更新。
func (r *PRRepository) Update(ctx context.Context, id uint64, cols map[string]any) error {
	return r.db.WithContext(ctx).Model(&model.PurchaseRequest{}).Where("id = ?", id).Updates(cols).Error
}

// UpdateVersioned 乐观锁：只有 version 还是读出来时的值才改，同时 version + 1。
// 返回改到的行数：0 说明这期间别人已经改过这张单（version 变了），调用方要放弃。
// 两个事务同时执行这条 UPDATE 时，后来的会等前一个提交（行锁），再拿最新的 version 比较。
func (r *PRRepository) UpdateVersioned(ctx context.Context, id uint64, version uint32, cols map[string]any) (int64, error) {
	cols["version"] = gorm.Expr("version + 1")
	res := r.db.WithContext(ctx).Model(&model.PurchaseRequest{}).
		Where("id = ? AND version = ?", id, version).Updates(cols)
	return res.RowsAffected, res.Error
}

// CreateApprovals 一次插入全部审批步骤。
func (r *PRRepository) CreateApprovals(ctx context.Context, recs []model.ApprovalRecord) error {
	return r.db.WithContext(ctx).Create(&recs).Error
}

// GetApproval 查某张单的第几步，走 uk_pr_step。
func (r *PRRepository) GetApproval(ctx context.Context, prID uint64, step int8) (*model.ApprovalRecord, error) {
	var rec model.ApprovalRecord
	err := r.db.WithContext(ctx).Where("pr_id = ? AND step_no = ?", prID, step).First(&rec).Error
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// UpdateApproval 改某一步的几列。
func (r *PRRepository) UpdateApproval(ctx context.Context, id uint64, cols map[string]any) error {
	return r.db.WithContext(ctx).Model(&model.ApprovalRecord{}).Where("id = ?", id).Updates(cols).Error
}

// SetApprovalStatus 把某张单第 step 步的状态改成 st（推进到下一步时把它从"未轮到"改成"待审批"）。
func (r *PRRepository) SetApprovalStatus(ctx context.Context, prID uint64, step int8, st model.ApprovalStatus) error {
	return r.db.WithContext(ctx).Model(&model.ApprovalRecord{}).
		Where("pr_id = ? AND step_no = ?", prID, step).Update("status", st).Error
}

// CloseLaterApprovals 驳回时把后面还没轮到的步骤关闭。
func (r *PRRepository) CloseLaterApprovals(ctx context.Context, prID uint64, afterStep int8) error {
	return r.db.WithContext(ctx).Model(&model.ApprovalRecord{}).
		Where("pr_id = ? AND step_no > ?", prID, afterStep).Update("status", model.ApprovalClosed).Error
}

// List 申请列表（申请人看到的就是"我的申请"）：数据权限拼进条件，按创建时间倒序分页。
// 返回这一页的单头和符合条件的总数。Count 和 Find 各建一次查询，不复用同一个 *gorm.DB（Count 会改它的状态）。
func (r *PRRepository) List(ctx context.Context, v Viewer, page, size int) ([]model.PurchaseRequest, int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&model.PurchaseRequest{}).Scopes(VisibleTo(v)).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.PurchaseRequest
	err := r.db.WithContext(ctx).Scopes(VisibleTo(v)).
		Order("purchase_request.created_at DESC, purchase_request.id DESC").
		Limit(size).Offset((page - 1) * size).
		Find(&list).Error
	return list, total, err
}

// ListTodo 待我审批：轮到我这个级别、还没人审的申请，从新到旧分页。走 approval_record 的 idx_level_status。
func (r *PRRepository) ListTodo(ctx context.Context, level int8, page, size int) ([]model.PurchaseRequest, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.PurchaseRequest{}).
		Joins("JOIN approval_record ar ON ar.pr_id = purchase_request.id").
		Where("ar.required_level = ? AND ar.status = ?", level, model.ApprovalPending).
		Session(&gorm.Session{}) // 下面 Count 和 Find 各用一份条件，互不影响
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []model.PurchaseRequest{}
	err := db.Order("purchase_request.id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error
	return list, total, err
}

// DoneRow "我已审批"的一行：哪张申请、我批的结果和意见，加上申请现在走到哪了。
type DoneRow struct {
	RecordID      uint64               `json:"record_id"` // 驳回后重新提交的申请会审不止一次，不能拿申请 id 当行的 key
	ID            uint64               `json:"id"`
	PRNo          string               `json:"pr_no" gorm:"column:pr_no"`
	Title         string               `json:"title"`
	RequesterName string               `json:"requester_name"`
	TotalAmount   decimal.Decimal      `json:"total_amount"`
	Status        model.PRStatus       `json:"status"`
	Result        model.ApprovalStatus `json:"result"` // 2 通过 3 驳回
	Comment       string               `json:"comment"`
	ActedAt       *time.Time           `json:"acted_at"`
}

// ListDone 我已审批：我本人点过通过或驳回的，最近审的在前。走 approval_record 的 idx_approver。
func (r *PRRepository) ListDone(ctx context.Context, approverID uint64, page, size int) ([]DoneRow, int64, error) {
	db := r.db.WithContext(ctx).Table("approval_record ar").
		Joins("JOIN purchase_request pr ON pr.id = ar.pr_id").
		Joins("LEFT JOIN user u ON u.id = pr.requester_id").
		Where("ar.approver_id = ? AND ar.status IN ?", approverID, []model.ApprovalStatus{model.ApprovalPassed, model.ApprovalRejected}).
		Session(&gorm.Session{})
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []DoneRow{}
	err := db.Select(`ar.id AS record_id, pr.id, pr.pr_no, pr.title, COALESCE(u.real_name, '') AS requester_name, pr.total_amount, pr.status,
			ar.status AS result, ar.comment, ar.acted_at`).
		Order("ar.acted_at DESC, ar.id DESC").Offset((page - 1) * size).Limit(size).Scan(&list).Error
	return list, total, err
}

// MaterialRepository：按 id 查物料；4-9 加了按关键字搜。
type MaterialRepository struct {
	db *gorm.DB
}

func NewMaterialRepository(db *gorm.DB) *MaterialRepository { return &MaterialRepository{db: db} }

// GetByIDs 一条 SQL 查出多个物料（WHERE id IN (...)），返回 id → 物料 的 map，方便按明细逐行取。
func (r *MaterialRepository) GetByIDs(ctx context.Context, ids []uint64) (map[uint64]model.Material, error) {
	var list []model.Material
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&list).Error; err != nil {
		return nil, err
	}
	m := make(map[uint64]model.Material, len(list))
	for _, x := range list {
		m[x.ID] = x
	}
	return m, nil
}

// SearchLike 用 LIKE '%关键字%' 在名称和规格里找（4-9 改前的做法，留给 esdemo 对比）。
// 开头有 %，idx_name 用不上（4-5：B+ 树按开头排序），只能把整张表一行行比过去。
func (r *MaterialRepository) SearchLike(ctx context.Context, q string, page, size int) ([]model.Material, int64, error) {
	like := "%" + q + "%"
	db := r.db.WithContext(ctx).Model(&model.Material{}).
		Where("status = 1 AND (name LIKE ? OR spec LIKE ?)", like, like)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.Material
	err := db.Order("id").Offset((page - 1) * size).Limit(size).Find(&list).Error
	return list, total, err
}

// Get 按 id 查一个物料，没有返回 gorm.ErrRecordNotFound。tx 为 nil 时用自己的连接。
func (r *MaterialRepository) Get(ctx context.Context, tx *gorm.DB, id uint64) (*model.Material, error) {
	if tx == nil {
		tx = r.db
	}
	var m model.Material
	if err := tx.WithContext(ctx).First(&m, id).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

// Update 改一个物料的这些列。tx 是调用方的事务。
func (r *MaterialRepository) Update(ctx context.Context, tx *gorm.DB, id uint64, cols map[string]any) error {
	return tx.WithContext(ctx).Model(&model.Material{}).Where("id = ?", id).Updates(cols).Error
}

// ---------- 6-1 修改和撤回申请 ----------

// MaxStep 这张单最大的步骤号。被驳回后改完再提交，新的审批步骤接着往后编号（旧记录留着当历史）。
func (r *PRRepository) MaxStep(ctx context.Context, prID uint64) (int8, error) {
	var n int8
	err := r.db.WithContext(ctx).Model(&model.ApprovalRecord{}).Where("pr_id = ?", prID).
		Select("COALESCE(MAX(step_no), 0)").Scan(&n).Error
	return n, err
}

// ReplaceItems 改申请时整体换掉明细：删旧的、插新的（在调用方的事务里）。
func (r *PRRepository) ReplaceItems(ctx context.Context, prID uint64, items []model.PRItem) error {
	if err := r.db.WithContext(ctx).Where("pr_id = ?", prID).Delete(&model.PRItem{}).Error; err != nil {
		return err
	}
	for i := range items {
		items[i].PRID = prID
	}
	return r.db.WithContext(ctx).Create(&items).Error
}

// CloseOpenApprovals 撤回时把还没审的步骤（未轮到、待审批）关闭。
func (r *PRRepository) CloseOpenApprovals(ctx context.Context, prID uint64) error {
	return r.db.WithContext(ctx).Model(&model.ApprovalRecord{}).
		Where("pr_id = ? AND status IN ?", prID, []model.ApprovalStatus{model.ApprovalWaiting, model.ApprovalPending}).
		Update("status", model.ApprovalClosed).Error
}
