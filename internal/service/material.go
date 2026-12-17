package service

import (
	"context"
	"errors"
	"log/slog"
	"strconv"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/apperr"
	"procurement/internal/auth"
	"procurement/internal/model"
	"procurement/internal/mq"
	"procurement/internal/repository"
	"procurement/internal/search"
)

var errMaterialNotFound = apperr.NotFound("物料不存在")

// MaterialService：物料搜索和修改（4-9）。申请人填申请、采购员维护物料时，都要先按关键字找到物料。
// MySQL 是正本，ES 是只用来搜的副本：改物料只改 MySQL，再通过 Kafka 的 material.changed 同步到 ES。
type MaterialService struct {
	db   *gorm.DB
	repo *repository.MaterialRepository
	es   *search.Client // nil 表示没配 ES，只用 LIKE
}

func NewMaterialService(db *gorm.DB, repo *repository.MaterialRepository, es *search.Client) *MaterialService {
	return &MaterialService{db: db, repo: repo, es: es}
}

// Search 按关键字搜物料，返回这一页和总条数。
// 先搜 ES；ES 出错（挂了、超时）就退回 MySQL LIKE：搜得慢一些、不认同义词，但不至于整个搜索不能用。
func (s *MaterialService) Search(ctx context.Context, q string, page, size int) ([]model.Material, int64, error) {
	if s.es != nil {
		list, total, err := s.es.Search(ctx, q, page, size)
		if err == nil {
			return list, total, nil
		}
		slog.WarnContext(ctx, "ES 搜索失败，退回 MySQL LIKE", "err", err)
	}
	return s.repo.SearchLike(ctx, q, page, size)
}

// MaterialInput 是修改物料要的数据。
type MaterialInput struct {
	Name     string
	Spec     string
	Unit     string
	Category string
	RefPrice decimal.Decimal
}

// Update 改物料。同一个事务里：改 material 表 + 往本地消息表插一条 material.changed（和 4-8 的审批一样）。
// 这里不直接调 ES：ES 挂了不影响改物料，消息留在表里，ES 好了以后补上。
func (s *MaterialService) Update(ctx context.Context, id uint64, in MaterialInput) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := s.repo.Get(ctx, tx, id); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errMaterialNotFound
			}
			return err
		}
		err := s.repo.Update(ctx, tx, id, map[string]any{
			"name": in.Name, "spec": in.Spec, "unit": in.Unit, "category": in.Category, "ref_price": in.RefPrice,
		})
		if err != nil {
			return err
		}
		return mq.Save(ctx, tx, mq.TopicMaterialChanged, strconv.FormatUint(id, 10), mq.MaterialChanged{MaterialID: id})
	})
}

// SyncToES 是 es-sync 消费者的处理函数：按 id 查 MySQL 里最新的物料，写进 ES；库里没有了就从 ES 删掉。
// 每次都查最新的再整条覆盖，所以同一条消息处理两次、两条消息先后颠倒，ES 里最后都是 MySQL 的最新内容（幂等）。
func (s *MaterialService) SyncToES(ctx context.Context, id uint64) error {
	m, err := s.repo.Get(ctx, nil, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.es.Delete(ctx, id)
	}
	if err != nil {
		return err
	}
	return s.es.Upsert(ctx, *m)
}

// ---------- 6-1 详情、列表、新建、停用、历史成交价 ----------

// Get 物料详情。
func (s *MaterialService) Get(ctx context.Context, id uint64) (*model.Material, error) {
	m, err := s.repo.Get(ctx, nil, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errMaterialNotFound
	}
	return m, err
}

// Page 不带关键字的列表（含停用的），维护物料的页面用；带关键字走 Search。
func (s *MaterialService) Page(ctx context.Context, page, size int) ([]model.Material, int64, error) {
	return s.repo.Page(ctx, page, size)
}

// Create 新建物料：和 Update 一样，同一个事务里插 material + 本地消息表的 material.changed，由消费者同步到 ES。
func (s *MaterialService) Create(ctx context.Context, code string, in MaterialInput) (*model.Material, error) {
	m := &model.Material{Code: code, Name: in.Name, Spec: in.Spec, Unit: in.Unit, Category: in.Category,
		RefPrice: in.RefPrice, Status: model.MaterialActive}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.Create(ctx, tx, m); err != nil {
			if isDuplicate(err) {
				return apperr.Conflict("物料编码已存在")
			}
			return err
		}
		return mq.Save(ctx, tx, mq.TopicMaterialChanged, strconv.FormatUint(m.ID, 10), mq.MaterialChanged{MaterialID: m.ID})
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

// SetStatus 启用、停用。停用的物料搜不到（ES 查询带 status = 1）、不能再建申请；同样经消息同步到 ES。
func (s *MaterialService) SetStatus(ctx context.Context, id uint64, status int8) error {
	if status != model.MaterialActive && status != model.MaterialDisabled {
		return apperr.BadRequest("status 只能是 1（启用）或 2（停用）")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := s.repo.Get(ctx, tx, id); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errMaterialNotFound
			}
			return err
		}
		if err := s.repo.Update(ctx, tx, id, map[string]any{"status": status}); err != nil {
			return err
		}
		return mq.Save(ctx, tx, mq.TopicMaterialChanged, strconv.FormatUint(id, 10), mq.MaterialChanged{MaterialID: id})
	})
}

// PriceHistory 某个物料最近 20 次成交价（给采购员比价、6-2 的助手用）。
// 6-1：申请人、审批人只看价格和时间，看不到成交给了哪家（字段权限：在后端去掉，不靠前端藏）。
func (s *MaterialService) PriceHistory(ctx context.Context, by Caller, id uint64) ([]repository.PricePoint, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	list, err := s.repo.PriceHistory(ctx, id, 20)
	if err != nil || auth.SeesSuppliers(by.Role) {
		return list, err
	}
	for i := range list {
		list[i].SupplierID, list[i].SupplierName, list[i].PONo = 0, "", ""
	}
	return list, nil
}
