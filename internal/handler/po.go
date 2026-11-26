package handler

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"procurement/internal/apperr"
	"procurement/internal/service"
)

type POHandler struct {
	svc *service.POService
}

func NewPOHandler(svc *service.POService) *POHandler { return &POHandler{svc: svc} }

type createPOReq struct {
	PRID       uint64 `json:"pr_id" binding:"required"`
	SupplierID uint64 `json:"supplier_id" binding:"required"`
	Items      []struct {
		MaterialID uint64          `json:"material_id" binding:"required"`
		UnitPrice  decimal.Decimal `json:"unit_price"`
	} `json:"items" binding:"required,min=1"`
}

// Create POST /purchase-orders
func (h *POHandler) Create(c *gin.Context) {
	var req createPOReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, apperr.BadRequest("参数错误: "+err.Error()))
		return
	}
	in := service.CreatePOInput{PRID: req.PRID, SupplierID: req.SupplierID, Prices: map[uint64]decimal.Decimal{}}
	for _, it := range req.Items {
		in.Prices[it.MaterialID] = it.UnitPrice
	}
	po, err := h.svc.CreatePO(c.Request.Context(), caller(c), in)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, po)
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

type createInvoiceReq struct {
	InvoiceNo   string `json:"invoice_no" binding:"required"`
	SupplierID  uint64 `json:"supplier_id" binding:"required"`
	POID        uint64 `json:"po_id" binding:"required"`
	InvoiceDate string `json:"invoice_date" binding:"required"` // "2026-11-25"
	Items       []struct {
		POItemID  uint64          `json:"po_item_id" binding:"required"`
		Quantity  uint32          `json:"quantity" binding:"required"`
		UnitPrice decimal.Decimal `json:"unit_price"`
	} `json:"items" binding:"required,min=1"`
}

// CreateInvoice POST /invoices：录入发票，录完自动三单匹配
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
	in := service.CreateInvoiceInput{InvoiceNo: req.InvoiceNo, SupplierID: req.SupplierID, POID: req.POID, InvoiceDate: date}
	for _, it := range req.Items {
		in.Lines = append(in.Lines, service.InvoiceLine{POItemID: it.POItemID, Quantity: it.Quantity, UnitPrice: it.UnitPrice})
	}
	inv, err := h.svc.CreateInvoice(c.Request.Context(), caller(c), in)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, inv)
}
