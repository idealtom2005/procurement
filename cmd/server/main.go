package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/logger"
	"procurement/internal/mq"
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

	// 组装各层的代码在 internal/app，cmd/demo 也用它
	r := app.New(cfg, gdb)

	// 4-8：后台跑投递程序和消费者。没配 Kafka 就不跑，审批照样成功，消息留在 outbox_event 里等以后发
	if len(cfg.Kafka.Brokers) > 0 {
		ctx := context.Background()
		if err := mq.EnsureTopic(cfg.Kafka.Brokers[0], mq.TopicPRApproved, 3); err != nil {
			slog.Warn("建 topic 失败（Kafka 没起来？），消息先留在本地消息表", "err", err)
		}
		relay, consumer := app.Background(cfg, gdb)
		defer consumer.Close()
		go relay.Run(ctx)
		go func() {
			if err := consumer.Run(ctx); err != nil {
				slog.Error("消费者退出", "err", err)
			}
		}()
	}

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	slog.Info("server starting", "addr", addr, "log_level", cfg.Log.Level)
	return r.Run(addr)
}
