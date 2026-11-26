package handler

import (
	"github.com/gin-gonic/gin"

	"procurement/internal/apperr"
	"procurement/internal/auth"
	"procurement/internal/service"
)

// handler 这一站只做三件事：解析请求 → 调 service → 写响应。不写业务规则。
type AuthHandler struct {
	svc *service.AuthService
}

func NewAuthHandler(svc *service.AuthService) *AuthHandler { return &AuthHandler{svc: svc} }

type loginReq struct {
	// binding:"required"：ShouldBindJSON 时检查这个字段不能为空，空了返回错误
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// Login POST /api/v1/auth/login（公开，不过 Auth）
func (h *AuthHandler) Login(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, apperr.ErrBadRequest)
		return
	}
	token, u, err := h.svc.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"token": token, "user": u})
}

// Me GET /api/v1/me：当前用户和他的权限点
func (h *AuthHandler) Me(c *gin.Context) {
	u, err := h.svc.Me(c.Request.Context(), userID(c))
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"user": u, "perms": auth.Perms(u.Role)})
}
