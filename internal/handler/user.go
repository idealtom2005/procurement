package handler

import (
	"strings"

	"github.com/gin-gonic/gin"

	"procurement/internal/model"
	"procurement/internal/service"
)

// UserHandler 用户管理（6-1，管理员）。
type UserHandler struct {
	svc *service.UserService
}

func NewUserHandler(svc *service.UserService) *UserHandler { return &UserHandler{svc: svc} }

// List GET /users?q=张&page=1&size=20
func (h *UserHandler) List(c *gin.Context) {
	page, size := pageArgs(c)
	list, total, err := h.svc.List(c.Request.Context(), strings.TrimSpace(c.Query("q")), page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}

type createUserReq struct {
	Username      string     `json:"username" binding:"required,max=32"`
	Password      string     `json:"password" binding:"required,max=72"` // bcrypt 只看前 72 个字节
	RealName      string     `json:"real_name" binding:"required,max=32"`
	Role          model.Role `json:"role" binding:"required"`
	ApprovalLevel int8       `json:"approval_level"`
	SupplierID    *uint64    `json:"supplier_id"` // 6-1：role = supplier 时必填
}

// Create POST /users
func (h *UserHandler) Create(c *gin.Context) {
	var req createUserReq
	if !bindJSON(c, &req) {
		return
	}
	u, err := h.svc.Create(c.Request.Context(), service.CreateUserInput{
		Username: req.Username, Password: req.Password, RealName: req.RealName, Role: req.Role, ApprovalLevel: req.ApprovalLevel, SupplierID: req.SupplierID,
	})
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, u)
}

// 指针：JSON 里没出现的字段是 nil，表示不改（PATCH 只改传了的那几项）
type updateUserReq struct {
	Role          *model.Role       `json:"role"`
	ApprovalLevel *int8             `json:"approval_level"`
	Status        *model.UserStatus `json:"status"`
	SupplierID    *uint64           `json:"supplier_id"`
}

// Update PATCH /users/:id
func (h *UserHandler) Update(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req updateUserReq
	if !bindJSON(c, &req) {
		return
	}
	in := service.UpdateUserInput{Role: req.Role, ApprovalLevel: req.ApprovalLevel, Status: req.Status, SupplierID: req.SupplierID}
	if err := h.svc.Update(c.Request.Context(), caller(c), id, in); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

// DashboardHandler 管理员看板（6-1）。
type DashboardHandler struct {
	svc *service.DashboardService
}

func NewDashboardHandler(svc *service.DashboardService) *DashboardHandler {
	return &DashboardHandler{svc: svc}
}

// Get GET /admin/dashboard
func (h *DashboardHandler) Get(c *gin.Context) {
	d, err := h.svc.Get(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, d)
}
