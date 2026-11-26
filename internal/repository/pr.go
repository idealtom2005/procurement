package repository

import (
	"context"

	"gorm.io/gorm"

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

// GetDetail 查单头，再用两条 SQL 查明细和审批记录（Preload：WHERE pr_id IN (...)）。
func (r *PRRepository) GetDetail(ctx context.Context, id uint64) (*model.PurchaseRequest, error) {
	var pr model.PurchaseRequest
	err := r.db.WithContext(ctx).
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

// CountApprovals 这张单一共几步，判断"是不是最后一步"。
func (r *PRRepository) CountApprovals(ctx context.Context, prID uint64) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.ApprovalRecord{}).Where("pr_id = ?", prID).Count(&n).Error
	return n, err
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

// ListTodo 待我审批：轮到我这个级别、还没人审的申请。走 approval_record 的 idx_level_status。
func (r *PRRepository) ListTodo(ctx context.Context, level int8) ([]model.PurchaseRequest, error) {
	var list []model.PurchaseRequest
	err := r.db.WithContext(ctx).
		Joins("JOIN approval_record ar ON ar.pr_id = purchase_request.id").
		Where("ar.required_level = ? AND ar.status = ?", level, model.ApprovalPending).
		Order("purchase_request.id").
		Find(&list).Error
	return list, err
}

// MaterialRepository：骨架只需要按 id 查物料。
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
