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
