package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/gin-gonic/gin"

	"procurement/internal/apperr"
	"procurement/internal/service"
)

// PriceScanHandler 异常成交价扫描（审批人、管理员）。
type PriceScanHandler struct {
	svc *service.PriceScanService
}

func NewPriceScanHandler(svc *service.PriceScanService) *PriceScanHandler {
	return &PriceScanHandler{svc: svc}
}

// Run POST /price-scans：扫一次。要等一两分钟，所以和采购助手一样用 SSE 推进度，
// 最后一条是 done（data 是完整结果）或 error。还没开始推就出错（比如别人正在扫），照常返回 JSON 错误。
func (h *PriceScanHandler) Run(c *gin.Context) {
	started := false
	push := func(v any) {
		if !started {
			started = true
			c.Header("Content-Type", "text/event-stream")
			c.Header("Cache-Control", "no-cache")
			c.Header("X-Accel-Buffering", "no")
			c.Status(200)
		}
		b, _ := json.Marshal(v)
		fmt.Fprintf(c.Writer, "data: %s\n\n", b)
		c.Writer.Flush()
	}
	v, err := h.svc.Run(c.Request.Context(), caller(c), func(e service.ScanEvent) { push(e) })
	switch {
	case err == nil:
		push(gin.H{"type": "done", "data": v})
	case !started:
		fail(c, err)
	default:
		msg := apperr.ErrInternal.Msg
		var ae *apperr.Error
		if errors.As(err, &ae) {
			msg = ae.Msg
		} else {
			slog.ErrorContext(c.Request.Context(), "price scan failed", "err", err)
		}
		push(gin.H{"type": "error", "text": msg})
	}
}

// Latest GET /price-scans/latest：最近一次的结果，没扫过 data 是 null。
func (h *PriceScanHandler) Latest(c *gin.Context) {
	v, err := h.svc.Latest(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, v)
}
