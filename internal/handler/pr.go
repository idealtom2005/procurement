package handler

import (
	"context"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"procurement/internal/apperr"
	"procurement/internal/model"
	"procurement/internal/service"
)

type PRHandler struct {
	svc *service.PRService
}

func NewPRHandler(svc *service.PRService) *PRHandler { return &PRHandler{svc: svc} }

// caller 把 Auth 中间件存进 c 的三个值打包成 service.Caller。
func caller(c *gin.Context) service.Caller {
	return service.Caller{
		ID:    c.GetUint64("userID"),
		Role:  c.MustGet("role").(model.Role),
		Level: c.MustGet("approvalLevel").(int8),
	}
}

// pathID 取 URL 里的 :id，比如 /purchase-requests/1/approve 里的 1。
func pathID(c *gin.Context) (uint64, error) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64) // 字符串 → uint64，10 进制、64 位
	if err != nil || id == 0 {
		return 0, apperr.BadRequest("id 不合法")
	}
	return id, nil
}

type createPRReq struct {
	Title  string `json:"title" binding:"required"`
	Reason string `json:"reason"`
	Items  []struct {
		MaterialID uint64           `json:"material_id" binding:"required"`
		Quantity   uint32           `json:"quantity" binding:"required"`
		EstPrice   *decimal.Decimal `json:"est_price"`
	} `json:"items" binding:"required,min=1"`
}

func (r createPRReq) input() service.CreatePRInput {
	in := service.CreatePRInput{Title: r.Title, Reason: r.Reason}
	for _, it := range r.Items {
		in.Items = append(in.Items, service.CreatePRItem{MaterialID: it.MaterialID, Quantity: it.Quantity, EstPrice: it.EstPrice})
	}
	return in
}

// Update PUT /purchase-requests/:id（6-1）：改草稿或被驳回的申请，改完是草稿
func (h *PRHandler) Update(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req createPRReq
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.Update(c.Request.Context(), caller(c), id, req.input()); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

// Cancel POST /purchase-requests/:id/cancel（6-1）：撤回草稿或审批中的申请
func (h *PRHandler) Cancel(c *gin.Context) {
	h.action(c, h.svc.Cancel)
}

// Create POST /purchase-requests
func (h *PRHandler) Create(c *gin.Context) {
	var req createPRReq
	if !bindJSON(c, &req) {
		return
	}
	pr, err := h.svc.Create(c.Request.Context(), caller(c), req.input())
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, pr)
}

// Get GET /purchase-requests/:id
func (h *PRHandler) Get(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	pr, err := h.svc.Get(c.Request.Context(), caller(c), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, pr)
}

// Submit POST /purchase-requests/:id/submit
func (h *PRHandler) Submit(c *gin.Context) {
	h.action(c, h.svc.Submit)
}

type commentReq struct {
	Comment string `json:"comment"`
}

// Approve POST /purchase-requests/:id/approve
func (h *PRHandler) Approve(c *gin.Context) {
	h.actionWithComment(c, h.svc.Approve)
}

// Reject POST /purchase-requests/:id/reject
func (h *PRHandler) Reject(c *gin.Context) {
	h.actionWithComment(c, h.svc.Reject)
}

// List GET /purchase-requests?page=1&size=20
func (h *PRHandler) List(c *gin.Context) {
	page, size := pageArgs(c)
	list, total, err := h.svc.List(c.Request.Context(), caller(c), page, size)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"list": list, "total": total, "page": page, "size": size})
}

// Todo GET /approvals/todo?page=1&size=20
func (h *PRHandler) Todo(c *gin.Context) {
	page, size := pageArgs(c)
	list, total, err := h.svc.Todo(c.Request.Context(), caller(c), page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}

// Done GET /approvals/done?page=1&size=20：我审批过的申请
func (h *PRHandler) Done(c *gin.Context) {
	page, size := pageArgs(c)
	list, total, err := h.svc.Done(c.Request.Context(), caller(c), page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}

// action / actionWithComment：提交、通过、驳回的 handler 都是"取 id → 调 service → 返回"，
// 把 service 的方法当参数传进来（Go 里函数也是值），省得写三遍一样的代码。
func (h *PRHandler) action(c *gin.Context, fn func(ctx context.Context, by service.Caller, id uint64) error) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	if err := fn(c.Request.Context(), caller(c), id); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

func (h *PRHandler) actionWithComment(c *gin.Context, fn func(ctx context.Context, by service.Caller, id uint64, comment string) error) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req commentReq
	_ = c.ShouldBindJSON(&req) // 意见可以不填（驳回时 service 会要求必填）
	if err := fn(c.Request.Context(), caller(c), id, req.Comment); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}
