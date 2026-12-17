package service

import (
	"context"
	"errors"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"procurement/internal/apperr"
	"procurement/internal/auth"	
	"procurement/internal/model"
	"procurement/internal/repository"
)

// QuoteService 供应商报价（6-1）：供应商维护自己的报价；申请人看均价；采购员看各家报价比价下单。
type QuoteService struct {
	quotes    *repository.QuoteRepository
	users     *repository.UserRepository
	materials *repository.MaterialRepository
}

func NewQuoteService(quotes *repository.QuoteRepository, users *repository.UserRepository, materials *repository.MaterialRepository) *QuoteService {
	return &QuoteService{quotes: quotes, users: users, materials: materials}
}

// mySupplier 供应商账号属于哪家。每次查库，不放进 token：管理员把账号改到别家，马上生效。
func (s *QuoteService) mySupplier(ctx context.Context, by Caller) (uint64, error) {
	u, err := s.users.GetByID(ctx, by.ID)
	if err != nil {
		return 0, err
	}
	if u.SupplierID == nil {
		return 0, apperr.Forbidden("这个账号没有绑定供应商")
	}
	return *u.SupplierID, nil
}

// MyList 我（供应商）的报价。
func (s *QuoteService) MyList(ctx context.Context, by Caller, page, size int) ([]model.Quote, int64, error) {
	sid, err := s.mySupplier(ctx, by)
	if err != nil {
		return nil, 0, err
	}
	return s.quotes.ListBySupplier(ctx, sid, page, size)
}

// Save 报价或改价：物料要存在且启用，价格大于 0。改价对已经下的订单没影响（订单存的是下单那一刻的价格）。
func (s *QuoteService) Save(ctx context.Context, by Caller, materialID uint64, price decimal.Decimal) error {
	sid, err := s.mySupplier(ctx, by)
	if err != nil {
		return err
	}
	if !price.IsPositive() {
		return apperr.BadRequest("报价必须大于 0")
	}
	m, err := s.materials.Get(ctx, nil, materialID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && m.Status != model.MaterialActive) {
		return apperr.BadRequest("物料不存在或已停用")
	}
	if err != nil {
		return err
	}
	return s.quotes.Upsert(ctx, sid, materialID, price.Round(2))
}

// SetStatus 上架、下架自己的报价。
func (s *QuoteService) SetStatus(ctx context.Context, by Caller, id uint64, status int8) error {
	if status != model.QuoteActive && status != model.QuoteOffline {
		return apperr.BadRequest("status 只能是 1（有效）或 2（下架）")
	}
	sid, err := s.mySupplier(ctx, by)
	if err != nil {
		return err
	}
	ok, err := s.quotes.SetStatus(ctx, id, sid, status)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.NotFound("报价不存在") // 别家的报价也当作不存在
	}
	return nil
}

// MaterialQuotes 某个物料的报价情况。字段按角色给（字段权限）：
// 所有人都有均价和报价家数；采购员、管理员才有各家报价明细和历史最低成交价。
type MaterialQuotes struct {
	AvgPrice   *decimal.Decimal `json:"avg_price"` // 没人报价时为 null，申请时退回参考价
	QuoteCount int              `json:"quote_count"`
	Quotes     []model.Quote    `json:"quotes,omitempty"`
	MinPrice   *decimal.Decimal `json:"min_price,omitempty"`
	HistMin    *decimal.Decimal `json:"hist_min_price,omitempty"`
}

func (s *QuoteService) ForMaterial(ctx context.Context, by Caller, materialID uint64) (*MaterialQuotes, error) {
	if _, err := s.materials.Get(ctx, nil, materialID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errMaterialNotFound
		}
		return nil, err
	}
	list, err := s.quotes.ActiveFor(ctx, []uint64{materialID})
	if err != nil {
		return nil, err
	}
	r := &MaterialQuotes{QuoteCount: len(list)}
	if avg, ok := avgPrice(list); ok {
		r.AvgPrice = &avg
	}
	if !auth.SeesSuppliers(by.Role) {
		return r, nil
	}
	r.Quotes = list
	if len(list) > 0 {
		r.MinPrice = &list[0].Price // ActiveFor 按价格从低到高
	}
	r.HistMin, err = s.quotes.HistMin(ctx, materialID)
	return r, err
}

// avgPrice 均价，保留 2 位小数。
func avgPrice(list []model.Quote) (decimal.Decimal, bool) {
	if len(list) == 0 {
		return decimal.Zero, false
	}
	sum := decimal.Zero
	for _, q := range list {
		sum = sum.Add(q.Price)
	}
	return sum.Div(decimal.NewFromInt(int64(len(list)))).Round(2), true
}
