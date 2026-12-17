package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"

	"procurement/internal/apperr"
	"procurement/internal/model"
	"procurement/internal/repository"
)

var errSupplierNotFound = apperr.NotFound("供应商不存在")

// SupplierService：供应商详情和修改。详情走 Redis 缓存。
type SupplierService struct {
	repo    *repository.SupplierRepository
	rdb     *redis.Client
	ttl     time.Duration
	nullTTL time.Duration
	sf      singleflight.Group // 零值就能用，不用初始化
}

func NewSupplierService(repo *repository.SupplierRepository, rdb *redis.Client, ttl, nullTTL time.Duration) *SupplierService {
	return &SupplierService{repo: repo, rdb: rdb, ttl: ttl, nullTTL: nullTTL}
}

func supplierKey(id uint64) string { return fmt.Sprintf("supplier:%d", id) }

// nullValue 是"库里没有这个 id"的占位值。缓存它，同一个不存在的 id 再来就不用查库了（防缓存穿透）。
const nullValue = "null"

// Get 查详情：先查 Redis，没有再查 MySQL，查到后写回 Redis。
func (s *SupplierService) Get(ctx context.Context, id uint64) (*model.Supplier, error) {
	key := supplierKey(id)
	// 1. 先查缓存
	b, err := s.rdb.Get(ctx, key).Bytes()
	if err == nil {
		if string(b) == nullValue {
			return nil, errSupplierNotFound
		}
		var sup model.Supplier
		if json.Unmarshal(b, &sup) == nil {
			return &sup, nil
		}
	} else if !errors.Is(err, redis.Nil) { // redis.Nil 表示没有这个 key；别的错误是 Redis 出了问题
		slog.WarnContext(ctx, "读缓存失败，改查数据库", "key", key, "err", err)
	}

	// 2. 缓存里没有，查数据库。同一个 key 同时没命中的请求，只让一个去查库，其他的等它的结果（防缓存击穿）
	v, err, _ := s.sf.Do(key, func() (any, error) { return s.load(ctx, id) })
	if err != nil {
		return nil, err
	}
	return v.(*model.Supplier), nil
}

// load 查数据库并写回缓存。
func (s *SupplierService) load(ctx context.Context, id uint64) (*model.Supplier, error) {
	key := supplierKey(id)
	sup, err := s.repo.Get(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// 库里也没有：缓存一个空值，过期时间短（新建的供应商最多晚 nullTTL 才查得到）
		s.rdb.Set(ctx, key, nullValue, s.nullTTL)
		return nil, errSupplierNotFound
	}
	if err != nil {
		return nil, err
	}

	// 3. 写回缓存。过期时间加一点随机（0～10%），同一批写进去的 key 不会在同一秒一起过期（防缓存雪崩）
	b, _ := json.Marshal(sup)
	ttl := s.ttl + rand.N(s.ttl/10)
	if err := s.rdb.Set(ctx, key, b, ttl).Err(); err != nil {
		slog.WarnContext(ctx, "写缓存失败", "key", key, "err", err)
	}
	return sup, nil
}

// UpdateInput 是可以改的字段。编码 code、准入状态不在这里改。
type UpdateInput struct {
	Name, ContactName, ContactPhone string
}

// Update 改名称和联系人：先改 MySQL，再删缓存（Cache Aside）。
// 删而不是写新值：下一次读没命中，自己去库里取最新的再写回。
func (s *SupplierService) Update(ctx context.Context, id uint64, in UpdateInput) error {
	n, err := s.repo.Update(ctx, id, in.Name, in.ContactName, in.ContactPhone)
	if err != nil {
		return err
	}
	if n == 0 {
		return errSupplierNotFound
	}
	// 库已经改成功了，删缓存失败不能让接口报错；旧值最多留到过期时间（ttl）
	if err := s.rdb.Del(ctx, supplierKey(id)).Err(); err != nil {
		slog.WarnContext(ctx, "删缓存失败，旧值要等过期", "key", supplierKey(id), "err", err)
	}
	return nil
}

// ---------- 6-1 列表、引入、准入审核、停用 ----------

// List 供应商列表。status 为 0 不过滤。
func (s *SupplierService) List(ctx context.Context, q string, status int8, page, size int) ([]model.Supplier, int64, error) {
	return s.repo.List(ctx, q, status, page, size)
}

// CreateInput 引入供应商要的数据。
type CreateInput struct {
	Code, Name, ContactName, ContactPhone string
}

// Create 采购员引入供应商：状态是"待审核"，管理员审核通过前不能下单。
func (s *SupplierService) Create(ctx context.Context, by Caller, in CreateInput) (*model.Supplier, error) {
	sup := &model.Supplier{Code: in.Code, Name: in.Name, ContactName: in.ContactName, ContactPhone: in.ContactPhone,
		Status: model.SupplierPending, CreatedBy: by.ID}
	if err := s.repo.Create(ctx, sup); err != nil {
		if isDuplicate(err) {
			return nil, apperr.Conflict("供应商编码已存在")
		}
		return nil, err
	}
	s.rdb.Del(ctx, supplierKey(sup.ID)) // 之前有人查过这个 id 留下的空值缓存，删掉
	return sup, nil
}

// Review 准入审核：通过 → 启用，驳回 → 驳回（必须写原因）。只能审"待审核"的，审核人不能是引入人（职责分离）。
func (s *SupplierService) Review(ctx context.Context, by Caller, id uint64, pass bool, note string) error {
	if !pass && note == "" {
		return apperr.BadRequest("驳回必须写原因")
	}
	sup, err := s.repo.Get(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errSupplierNotFound
	}
	if err != nil {
		return err
	}
	if sup.CreatedBy == by.ID {
		return apperr.Forbidden("审核人不能是引入这家供应商的人")
	}
	to := model.SupplierRejected
	if pass {
		to = model.SupplierActive
	}
	ok, err := s.repo.UpdateIfStatus(ctx, id, model.SupplierPending, map[string]any{
		"status": to, "reviewed_by": by.ID, "reviewed_at": time.Now(), "review_note": note,
	})
	if err != nil {
		return err
	}
	if !ok {
		return apperr.ErrBadStatus // 不是待审核（已经审过了）
	}
	s.delCache(ctx, id)
	return nil
}

// SetStatus 停用（启用 → 停用）或重新启用（停用 → 启用）。停用后不能再下单，历史单据照常显示。
func (s *SupplierService) SetStatus(ctx context.Context, id uint64, to int8) error {
	var from int8
	switch to {
	case model.SupplierDisabled:
		from = model.SupplierActive
	case model.SupplierActive:
		from = model.SupplierDisabled
	default:
		return apperr.BadRequest("status 只能是 2（启用）或 4（停用）")
	}
	ok, err := s.repo.UpdateIfStatus(ctx, id, from, map[string]any{"status": to})
	if err != nil {
		return err
	}
	if !ok {
		if _, err := s.repo.Get(ctx, id); errors.Is(err, gorm.ErrRecordNotFound) {
			return errSupplierNotFound
		}
		return apperr.ErrBadStatus
	}
	s.delCache(ctx, id)
	return nil
}

// delCache 改完库删缓存（Cache Aside，和 Update 一样），删失败只记日志。
func (s *SupplierService) delCache(ctx context.Context, id uint64) {
	if err := s.rdb.Del(ctx, supplierKey(id)).Err(); err != nil {
		slog.WarnContext(ctx, "删缓存失败，旧值要等过期", "key", supplierKey(id), "err", err)
	}
}
