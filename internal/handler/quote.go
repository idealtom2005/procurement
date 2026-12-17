package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"procurement/internal/service"
)

// QuoteHandler 供应商报价（6-1）。
type QuoteHandler struct {
	svc *service.QuoteService
}

func NewQuoteHandler(svc *service.QuoteService) *QuoteHandler { return &QuoteHandler{svc: svc} }

// MyList GET /supplier-quotes：供应商看自己的报价
func (h *QuoteHandler) MyList(c *gin.Context) {
	page, size := pageArgs(c)
	list, total, err := h.svc.MyList(c.Request.Context(), caller(c), page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}

type saveQuoteReq struct {
	MaterialID uint64          `json:"material_id" binding:"required"`
	Price      decimal.Decimal `json:"price"`
}

// Save POST /supplier-quotes：报价或改价（同一个物料再报一次就是改价）
func (h *QuoteHandler) Save(c *gin.Context) {
	var req saveQuoteReq
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.Save(c.Request.Context(), caller(c), req.MaterialID, req.Price); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

// SetStatus PATCH /supplier-quotes/:id/status：{"status": 2} 下架，{"status": 1} 重新上架
func (h *QuoteHandler) SetStatus(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req statusReq
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.SetStatus(c.Request.Context(), caller(c), id, req.Status); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

// ForMaterial GET /materials/:id/quotes：均价（所有人）；各家报价、历史最低成交价（采购员、管理员）
func (h *QuoteHandler) ForMaterial(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	r, err := h.svc.ForMaterial(c.Request.Context(), caller(c), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, r)
}
