package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/logger"
	"procurement/internal/mq"
	"procurement/internal/search"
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

	// 4-9：ES 里还没有物料索引就按 mapping 建一个（空的，要再跑 go run ./cmd/esindex 导入）。
	// 不建的话，消费者第一次写进去时 ES 会按猜的类型自动建索引，就没有 IK 分词了。
	if cfg.ES.Addr != "" {
		if err := search.New(cfg.ES.Addr, cfg.ES.Index).EnsureIndex(context.Background()); err != nil {
			slog.Warn("建 ES 索引失败（ES 没起来？），搜索先退回 MySQL", "err", err)
		}
	}

	// 组装各层的代码在 internal/app，cmd/demo 也用它
	r := app.New(cfg, gdb)

	// bgCtx 管后台程序：退出时先等 HTTP 请求做完，再让它们停
	bgCtx, stopBg := context.WithCancel(context.Background())
	defer stopBg()
	var bg sync.WaitGroup

	// 4-8：后台跑投递程序和消费者。没配 Kafka 就不跑，审批照样成功，消息留在 outbox_event 里等以后发
	if len(cfg.Kafka.Brokers) > 0 {
		for _, topic := range []string{mq.TopicPRApproved, mq.TopicMaterialChanged} {
			if err := mq.EnsureTopic(cfg.Kafka.Brokers[0], topic, 3); err != nil {
				slog.Warn("建 topic 失败（Kafka 没起来？），消息先留在本地消息表", "topic", topic, "err", err)
			}
		}
		relay, consumers := app.Background(cfg, gdb)
		bg.Go(func() { relay.Run(bgCtx) })
		for _, c := range consumers {
			bg.Go(func() {
				if err := c.Run(bgCtx); err != nil {
					slog.Error("消费者退出", "err", err)
				}
				c.Close() // 主动离开消费者组，分区马上交给别的副本；不关的话要等超时才会重新分
			})
		}
	}

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	// 不设写超时：助手的 SSE 回答最长 90 秒，异常扫描最长 4 分钟
	srv := &http.Server{Addr: addr, Handler: r, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("server starting", "addr", addr, "log_level", cfg.Log.Level)

	// 收到 Ctrl+C，或 docker stop、K8s 停副本发来的 SIGTERM 时，ctx 结束
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errc: // 端口被占等，根本没起来
		return err
	case <-ctx.Done():
	}

	// 优雅停机：1. 不收新请求，手上的最多等 30 秒做完
	slog.Info("正在停止，等进行中的请求结束")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err = srv.Shutdown(sctx)
	if err != nil {
		slog.Warn("有请求没等到结束就断开了", "err", err)
	}
	// 2. 再停后台程序，等手上这一批消息发完、标好
	stopBg()
	bg.Wait()
	slog.Info("已停止")
	return nil
}

// shutdownTimeout 停机时最多等请求多久。K8s 的 terminationGracePeriodSeconds、Compose 的 stop_grace_period 要比它长，不然没等完就被强制杀掉
const shutdownTimeout = 30 * time.Second
