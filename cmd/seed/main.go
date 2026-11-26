// seed 写入本地开发用的账号、供应商、物料，可以重复执行（已存在的按用户名、编码更新成这里的值）。
//
//	go run ./cmd/seed
//
// 所有账号的密码相同，只用于本地开发：默认是 devdata.DevPassword，可以用环境变量 SEED_PASSWORD 改。
// 数据内容在 internal/devdata，cmd/demo 也用它。
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
	"procurement/internal/repository"
)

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

	password := devdata.DevPassword
	if v := os.Getenv("SEED_PASSWORD"); v != "" {
		password = v
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := devdata.SeedUsers(ctx, gdb, password); err != nil {
		return err
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		return err
	}

	list, err := repository.NewUserRepository(gdb).List(ctx)
	if err != nil {
		return err
	}
	fmt.Println("\nid  username  real_name  role       level  status")
	for _, u := range list {
		fmt.Printf("%-3d %-9s %-9s  %-10s %-6d %d\n", u.ID, u.Username, u.RealName, u.Role, u.ApprovalLevel, u.Status)
	}
	return nil
}
