package handler

import (
	"github.com/gin-gonic/gin"

	"procurement/internal/apperr"
	"procurement/internal/service"
)

type SupplierHandler struct {
	svc *service.SupplierService
}

func NewSupplierHandler(svc *service.SupplierService) *SupplierHandler {
	return &SupplierHandler{svc: svc}
}

// Get GET /suppliers/:id
func (h *SupplierHandler) Get(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	sup, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, sup)
}

type updateSupplierReq struct {
	Name         string `json:"name" binding:"required,max=100"`
	ContactName  string `json:"contact_name" binding:"max=32"`
	ContactPhone string `json:"contact_phone" binding:"max=20"`
}

// Update PUT /suppliers/:id
func (h *SupplierHandler) Update(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req updateSupplierReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, apperr.BadRequest("参数错误: "+err.Error()))
		return
	}
	in := service.UpdateInput{Name: req.Name, ContactName: req.ContactName, ContactPhone: req.ContactPhone}
	if err := h.svc.Update(c.Request.Context(), id, in); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}
