package handler

import (
	"strconv"
	"strings"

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

// List GET /suppliers?q=华信&status=2&page=1&size=20
func (h *SupplierHandler) List(c *gin.Context) {
	page, size := pageArgs(c)
	status, _ := strconv.Atoi(c.DefaultQuery("status", "0"))
	list, total, err := h.svc.List(c.Request.Context(), strings.TrimSpace(c.Query("q")), int8(status), page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}

type createSupplierReq struct {
	Code         string `json:"code" binding:"required,max=32"`
	Name         string `json:"name" binding:"required,max=100"`
	ContactName  string `json:"contact_name" binding:"max=32"`
	ContactPhone string `json:"contact_phone" binding:"max=20"`
}

// Create POST /suppliers：采购员引入，状态"待审核"
func (h *SupplierHandler) Create(c *gin.Context) {
	var req createSupplierReq
	if !bindJSON(c, &req) {
		return
	}
	sup, err := h.svc.Create(c.Request.Context(), caller(c), service.CreateInput{
		Code: req.Code, Name: req.Name, ContactName: req.ContactName, ContactPhone: req.ContactPhone,
	})
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, sup)
}

// Approve POST /suppliers/:id/approve
func (h *SupplierHandler) Approve(c *gin.Context) { h.review(c, true) }

// Reject POST /suppliers/:id/reject
func (h *SupplierHandler) Reject(c *gin.Context) { h.review(c, false) }

func (h *SupplierHandler) review(c *gin.Context, pass bool) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req commentReq
	_ = c.ShouldBindJSON(&req) // 通过可以不写意见，驳回 service 要求必填
	if err := h.svc.Review(c.Request.Context(), caller(c), id, pass, req.Comment); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

type statusReq struct {
	Status int8 `json:"status" binding:"required"`
}

// SetStatus PATCH /suppliers/:id/status：{"status": 4} 停用，{"status": 2} 重新启用
func (h *SupplierHandler) SetStatus(c *gin.Context) {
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
