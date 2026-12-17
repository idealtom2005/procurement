package handler

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"procurement/internal/apperr"
	"procurement/internal/model"
	"procurement/internal/service"
)

type MaterialHandler struct {
	svc *service.MaterialService
}

func NewMaterialHandler(svc *service.MaterialService) *MaterialHandler {
	return &MaterialHandler{svc: svc}
}

// Search GET /materials?q=显示器&page=1&size=20
// 6-1：不带 q 时按 id 倒序列出全部（含停用的），维护物料的页面用；带 q 走 ES 搜索（只搜启用的）。
func (h *MaterialHandler) Search(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if len([]rune(q)) > 50 {
		fail(c, apperr.BadRequest("q 最多 50 个字"))
		return
	}
	page, size := pageArgs(c)
	var list []model.Material
	var total int64
	var err error
	if q == "" {
		list, total, err = h.svc.Page(c.Request.Context(), page, size)
	} else {
		list, total, err = h.svc.Search(c.Request.Context(), q, page, size)
	}
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"list": list, "total": total, "page": page, "size": size})
}

type updateMaterialReq struct {
	Name     string          `json:"name" binding:"required,max=100"`
	Spec     string          `json:"spec" binding:"max=100"`
	Unit     string          `json:"unit" binding:"required,max=16"`
	Category string          `json:"category" binding:"max=32"`
	RefPrice decimal.Decimal `json:"ref_price"`
}

// Update PUT /materials/:id（采购员维护物料）
func (h *MaterialHandler) Update(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req updateMaterialReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, apperr.BadRequest("参数错误: "+err.Error()))
		return
	}
	if req.RefPrice.IsNegative() {
		fail(c, apperr.BadRequest("参考价不能是负数"))
		return
	}
	in := service.MaterialInput{Name: req.Name, Spec: req.Spec, Unit: req.Unit, Category: req.Category, RefPrice: req.RefPrice}
	if err := h.svc.Update(c.Request.Context(), id, in); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

// Get GET /materials/:id
func (h *MaterialHandler) Get(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	m, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, m)
}

type createMaterialReq struct {
	Code string `json:"code" binding:"required,max=32"`
	updateMaterialReq
}

// Create POST /materials：新建物料，经 Kafka 同步到 ES
func (h *MaterialHandler) Create(c *gin.Context) {
	var req createMaterialReq
	if !bindJSON(c, &req) {
		return
	}
	if req.RefPrice.IsNegative() {
		fail(c, apperr.BadRequest("参考价不能是负数"))
		return
	}
	in := service.MaterialInput{Name: req.Name, Spec: req.Spec, Unit: req.Unit, Category: req.Category, RefPrice: req.RefPrice}
	m, err := h.svc.Create(c.Request.Context(), req.Code, in)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, m)
}

// SetStatus PATCH /materials/:id/status：{"status": 2} 停用，{"status": 1} 启用
func (h *MaterialHandler) SetStatus(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req statusReq
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.SetStatus(c.Request.Context(), id, req.Status); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

// PriceHistory GET /materials/:id/price-history：最近 20 次成交价
func (h *MaterialHandler) PriceHistory(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	list, err := h.svc.PriceHistory(c.Request.Context(), caller(c), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"list": list})
}
