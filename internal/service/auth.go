// Package service 是业务规则所在的一层：校验、判断状态、开事务。
// 它不认识 gin：用户是谁由 handler 作为参数传进来，所以脚本和测试也能直接调用。
package service

import (
	"context"
	"errors"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"procurement/internal/apperr"
	"procurement/internal/auth"
	"procurement/internal/model"
	"procurement/internal/repository"
)

type AuthService struct {
	users  *repository.UserRepository
	secret []byte
	ttl    time.Duration
}

func NewAuthService(users *repository.UserRepository, secret []byte, ttl time.Duration) *AuthService {
	return &AuthService{users: users, secret: secret, ttl: ttl}
}

// Login 校验用户名密码，成功返回 token 和用户。
func (s *AuthService) Login(ctx context.Context, username, password string) (string, *model.User, error) {
	u, err := s.users.GetByUsername(ctx, username) // 走 uk_username
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil, apperr.ErrBadCredentials // 用户不存在和密码错返回同一个错误，不让人试出哪些用户名存在
	}
	if err != nil {
		return "", nil, err
	}
	// 从库里那串哈希取出盐和 cost，对输入的密码再算一遍，比较结果
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return "", nil, apperr.ErrBadCredentials
	}
	if u.Status != model.UserActive {
		return "", nil, apperr.ErrUserDisabled // 先验密码再看停用：密码都不对的人，不告诉他账号状态
	}
	token, err := auth.Sign(s.secret, u, s.ttl)
	if err != nil {
		return "", nil, err
	}
	return token, u, nil
}

// Me 返回当前用户。
func (s *AuthService) Me(ctx context.Context, uid uint64) (*model.User, error) {
	return s.users.GetByID(ctx, uid)
}
