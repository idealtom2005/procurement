// seed 写入本地开发用的账号，可以重复执行（已存在的用户名会被更新成这里的值）。
//
//	go run ./cmd/seed
//
// 所有账号的密码相同，只用于本地开发：默认是下面的 devPassword，可以用环境变量 SEED_PASSWORD 改。
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"golang.org/x/crypto/bcrypt"

	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/logger"
	"procurement/internal/model"
	"procurement/internal/repository"
)

const devPassword = "dev123456"

// 七个启用的账号覆盖四个角色和三个审批级别；1 级审批人故意有两个（李四、周八），P1-4 测并发审批要用。
// 孙九是停用账号，模块 4 测"停用的用户不能登录"。
var users = []model.User{
	{Username: "admin", RealName: "管理员", Role: model.RoleAdmin},
	{Username: "zhangsan", RealName: "张三", Role: model.RoleRequester},
	{Username: "lisi", RealName: "李四", Role: model.RoleApprover, ApprovalLevel: 1},
	{Username: "zhouba", RealName: "周八", Role: model.RoleApprover, ApprovalLevel: 1},
	{Username: "wangwu", RealName: "王五", Role: model.RoleApprover, ApprovalLevel: 2},
	{Username: "zhaoliu", RealName: "赵六", Role: model.RoleApprover, ApprovalLevel: 3},
	{Username: "chenqi", RealName: "陈七", Role: model.RoleBuyer},
	{Username: "sunjiu", RealName: "孙九", Role: model.RoleRequester, Status: model.UserDisabled},
}

func main() {
	if err := run(); err != nil {
		slog.Error("seed 失败", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	log, err := logger.New(cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		return err
	}
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	repo := repository.NewUserRepository(gdb)

	password := devPassword
	if v := os.Getenv("SEED_PASSWORD"); v != "" {
		password = v
	}
	// bcrypt 每次哈希都带随机盐，所以同一个密码每次结果都不同；比对时用 bcrypt.CompareHashAndPassword
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("生成密码哈希: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	for i := range users {
		u := &users[i] // 取切片元素的地址，改的是切片里那一个，不是副本
		u.PasswordHash = string(hash)
		if u.Status == 0 { // 结构体字面量里没写 Status 的，零值是 0，补成启用
			u.Status = model.UserActive
		}
		if err := repo.UpsertByUsername(ctx, u); err != nil {
			return fmt.Errorf("写入用户 %s: %w", u.Username, err)
		}
	}

	list, err := repo.List(ctx)
	if err != nil {
		return err
	}
	fmt.Println("\nid  username  real_name  role       level  status")
	for _, u := range list {
		fmt.Printf("%-3d %-9s %-9s  %-10s %-6d %d\n", u.ID, u.Username, u.RealName, u.Role, u.ApprovalLevel, u.Status)
	}
	return nil
}
