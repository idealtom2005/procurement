package service

import (
	"context"
	"errors"
	"log/slog"
	"strconv"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/apperr"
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
