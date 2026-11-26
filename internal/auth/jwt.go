// Package auth：签发和校验 JWT，以及"角色 → 权限点"表。
// 不依赖 gin，中间件（middleware 包）和登录 service 都用它。
package auth

import (
	"time"

	"github.com/golang-jwt/jwt/v5"

	"procurement/internal/model"
)

// Claims 是 JWT 中间那一段的内容。谁都能 base64 解码看到，所以只放 uid、角色，不放密码、手机号。
type Claims struct {
	UID                  uint64     `json:"uid"`
	Role                 model.Role `json:"role"`
	ApprovalLevel        int8       `json:"lvl"` // 审批时要比"这一步要几级"，放进 token 省得每次查库
	jwt.RegisteredClaims            // 嵌入标准字段：ExpiresAt（exp）等
}

// Sign 登录成功时调用：把 uid、角色、过期时间签成一串 token。
func Sign(secret []byte, u *model.User, ttl time.Duration) (string, error) {
	claims := Claims{
		UID:           u.ID,
		Role:          u.Role,
		ApprovalLevel: u.ApprovalLevel,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
}

// Parse 每个请求都调用：拆三段 → 验签名 → 看过期 → 把内容填进 Claims。任何一步不对都返回 err。
func Parse(secret []byte, raw string) (*Claims, error) {
	var claims Claims
	_, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		return secret, nil // 告诉库用哪个密钥验签名
	}, jwt.WithValidMethods([]string{"HS256"})) // 只认 HS256，防止别人把头里的算法改成 none
	if err != nil {
		return nil, err
	}
	return &claims, nil
}
