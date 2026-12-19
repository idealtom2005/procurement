package handler

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"procurement/internal/apperr"
	"procurement/internal/model"
	"procurement/internal/repository"
	"procurement/internal/service"
)

type POHandler struct {
	svc *service.POService
}

func NewPOHandler(svc *service.POService) *POHandler { return &POHandler{svc: svc} }

// 6-1：每个物料选一家供应商，不传价格（成交价 = 这家的报价）；没选最低报价要写理由
type createPOReq struct {
	PRID  uint64 `json:"pr_id" binding:"required"`
	Items []struct {
		MaterialID uint64 `json:"material_id" binding:"required"`
		SupplierID uint64 `json:"supplier_id" binding:"required"`
		Reason     string `json:"reason"`
	} `json:"items" binding:"required,min=1"`
}

// Create POST /purchase-orders：按供应商拆成几张订单，返回 {list: [订单...]}
func (h *POHandler) Create(c *gin.Context) {
	var req createPOReq
	if !bindJSON(c, &req) {
		return
	}
	in := service.CreatePOInput{PRID: req.PRID}
	for _, it := range req.Items {
		in.Lines = append(in.Lines, service.OrderLine{MaterialID: it.MaterialID, SupplierID: it.SupplierID, Reason: it.Reason})
	}
	list, err := h.svc.CreatePO(c.Request.Context(), caller(c), in)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"list": list})
}

type receiveByPRReq struct {
	Items []struct {
		MaterialID uint64 `json:"material_id" binding:"required"`
		Quantity   uint32 `json:"quantity"`
	} `json:"items" binding:"required,min=1"`
}

// ReceiveByPR POST /purchase-requests/:id/receipts（6-1）：申请人按物料确认收货，后端分到各张订单
func (h *POHandler) ReceiveByPR(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req receiveByPRReq
	if !bindJSON(c, &req) {
		return
	}
	in := make([]service.MaterialReceipt, 0, len(req.Items))
	for _, it := range req.Items {
		in = append(in, service.MaterialReceipt{MaterialID: it.MaterialID, Quantity: it.Quantity})
	}
	grs, err := h.svc.ReceiveByPR(c.Request.Context(), caller(c), id, in)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"list": grs})
}

// Get GET /purchase-orders/:id
func (h *POHandler) Get(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	po, err := h.svc.GetPO(c.Request.Context(), caller(c), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, po)
}

type receiveReq struct {
	Items []struct {
		POItemID uint64 `json:"po_item_id" binding:"required"`
		Quantity uint32 `json:"quantity" binding:"required"`
	} `json:"items" binding:"required,min=1"`
}

// Receive POST /purchase-orders/:id/receipts
func (h *POHandler) Receive(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req receiveReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, apperr.BadRequest("参数错误: "+err.Error()))
		return
	}
	lines := make([]service.ReceiveLine, 0, len(req.Items))
	for _, it := range req.Items {
		lines = append(lines, service.ReceiveLine{POItemID: it.POItemID, Quantity: it.Quantity})
	}
	gr, err := h.svc.Receive(c.Request.Context(), caller(c), id, lines)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gr)
}

// 6-1：供应商开票。供应商由账号决定、单价按订单价，请求里只要发票号、日期、每行数量
type createInvoiceReq struct {
	InvoiceNo   string `json:"invoice_no" binding:"required,max=32"`
	POID        uint64 `json:"po_id" binding:"required"`
	InvoiceDate string `json:"invoice_date" binding:"required"` // "2026-11-25"
	Items       []struct {
		POItemID uint64 `json:"po_item_id" binding:"required"`
		Quantity uint32 `json:"quantity" binding:"required"`
	} `json:"items" binding:"required,min=1"`
}

// CreateInvoice POST /invoices：供应商开发票，开完自动三单匹配
func (h *POHandler) CreateInvoice(c *gin.Context) {
	var req createInvoiceReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, apperr.BadRequest("参数错误: "+err.Error()))
		return
	}
	// Go 的日期格式用固定的参考时间 2006-01-02 来写，不是 yyyy-MM-dd
	date, err := time.ParseInLocation("2006-01-02", req.InvoiceDate, time.Local)
	if err != nil {
		fail(c, apperr.BadRequest("invoice_date 格式应为 2006-01-02"))
		return
	}
	in := service.CreateInvoiceInput{InvoiceNo: req.InvoiceNo, POID: req.POID, InvoiceDate: date}
	for _, it := range req.Items {
		in.Lines = append(in.Lines, service.InvoiceLine{POItemID: it.POItemID, Quantity: it.Quantity})
	}
	inv, err := h.svc.CreateInvoice(c.Request.Context(), caller(c), in)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, inv)
}

// List GET /purchase-orders?status=0&page=1&size=20（6-1）：status 不传就是全部，0 是待下单；
// todo=ship 只要没发完货的、todo=invoice 只要有货没开票的（供应商的待办）
func (h *POHandler) List(c *gin.Context) {
	page, size := pageArgs(c)
	var status *model.POStatus
	if v := c.Query("status"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 5 {
			fail(c, apperr.BadRequest("status 只能是 0～5"))
			return
		}
		st := model.POStatus(n)
		status = &st
	}
	todo := c.Query("todo")
	if todo != "" && todo != repository.TodoShip && todo != repository.TodoInvoice {
		fail(c, apperr.BadRequest("todo 只能是 ship 或 invoice"))
		return
	}
	list, total, err := h.svc.ListPO(c.Request.Context(), caller(c), status, todo, page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}

// GetInvoice GET /invoices/:id（6-1）
func (h *POHandler) GetInvoice(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	inv, err := h.svc.GetInvoice(c.Request.Context(), caller(c), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, inv)
}

// Rematch POST /invoices/:id/rematch（6-1）：补收货以后重新三单匹配
func (h *POHandler) Rematch(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	inv, err := h.svc.Rematch(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, inv)
}

type shipReq struct {
	Items []struct {
		POItemID uint64 `json:"po_item_id" binding:"required"`
		Quantity uint32 `json:"quantity"`
	} `json:"items" binding:"required,min=1"`
}

// Ship POST /purchase-orders/:id/shipments（6-1）：供应商按物料分批发货
func (h *POHandler) Ship(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	var req shipReq
	if !bindJSON(c, &req) {
		return
	}
	lines := make([]service.ReceiveLine, 0, len(req.Items))
	for _, it := range req.Items {
		lines = append(lines, service.ReceiveLine{POItemID: it.POItemID, Quantity: it.Quantity})
	}
	sh, err := h.svc.Ship(c.Request.Context(), caller(c), id, lines)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, sh)
}

// ListInvoices GET /invoices?match_status=2&pay_status=0（6-1）：财务的应付、供应商的待收款
func (h *POHandler) ListInvoices(c *gin.Context) {
	page, size := pageArgs(c)
	var f repository.InvoiceFilter
	if v := c.Query("match_status"); v != "" {
		n, _ := strconv.Atoi(v)
		f.MatchStatus = int8(n)
	}
	if v := c.Query("pay_status"); v != "" {
		n, _ := strconv.Atoi(v)
		p := int8(n)
		f.PayStatus = &p
	}
	list, total, err := h.svc.ListInvoices(c.Request.Context(), caller(c), f, page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}

// Pay POST /invoices/:id/pay（6-1）：财务放款
func (h *POHandler) Pay(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		fail(c, err)
		return
	}
	if err := h.svc.Pay(c.Request.Context(), caller(c), id); err != nil {
		fail(c, err)
		return
	}
	ok(c, nil)
}

// Receivable GET /receipts/todo?page=1&size=20（6-1）：申请人待收货的物料
func (h *POHandler) Receivable(c *gin.Context) {
	page, size := pageArgs(c)
	list, total, err := h.svc.Receivable(c.Request.Context(), caller(c), page, size)
	if err != nil {
		fail(c, err)
		return
	}
	okList(c, list, total, page, size)
}
