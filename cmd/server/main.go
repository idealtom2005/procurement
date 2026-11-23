package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/handler"
	"procurement/internal/logger"
	"procurement/internal/router"
)

func main() {
	cfgPath := flag.String("config", "config.yaml", "配置文件路径")
	flag.Parse()

	// main 只做一件事：run 出错就打日志、退出码 1。
	// 真正的启动逻辑放在 run 里，用 return err 代替到处 log.Fatal（原因见笔记的语法部分）
	if err := run(*cfgPath); err != nil {
		slog.Error("启动失败", "err", err)
		os.Exit(1)
	}
}

func run(cfgPath string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	log, err := logger.New(cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		return err
	}
	// 设成默认 logger 以后，任何包里直接调 slog.Info(...) 都用这个配置
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}

	// 组装：从底层往上构造，每一层只依赖它下面那一层（和 T2-4 一样）
	r := router.New(cfg.Server.Mode, router.Handlers{
		Health: handler.NewHealthHandler(gdb),
	})

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	slog.Info("server starting", "addr", addr, "log_level", cfg.Log.Level)
	return r.Run(addr)
}
