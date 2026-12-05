package handler

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"procurement/internal/apperr"
	"procurement/internal/service"
)

type MaterialHandler struct {
	svc *service.MaterialService
}

func NewMaterialHandler(svc *service.MaterialService) *MaterialHandler {
	return &MaterialHandler{svc: svc}
}

// Search GET /materials?q=显示器&page=1&size=20
func (h *MaterialHandler) Search(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" || len([]rune(q)) > 50 {
		fail(c, apperr.BadRequest("q 必填，最多 50 个字"))
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	list, total, err := h.svc.Search(c.Request.Context(), q, page, size)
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
