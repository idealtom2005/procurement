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

	// 默认只补缺，不覆盖页面上改过的数据；要把账号、供应商、物料恢复成初始值：SEED_RESET=1 go run ./cmd/seed
	devdata.KeepExisting = os.Getenv("SEED_RESET") != "1"

	password := devdata.DevPassword
	if v := os.Getenv("SEED_PASSWORD"); v != "" {
		password = v
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // 6-1：要写约 600 条报价、造历史单据，10 秒不够
	defer cancel()

	if err := devdata.SeedUsers(ctx, gdb, password); err != nil {
		return err
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		return err
	}
	if err := devdata.SeedHistory(ctx, gdb); err != nil { // 6-1：历史成交、待发货、待开票、待放款的演示数据，只造一次
		return err
	}
	if err := devdata.SeedPriceScan(ctx, gdb); err != nil { // 异常成交价扫描的演示数据，只造一次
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
