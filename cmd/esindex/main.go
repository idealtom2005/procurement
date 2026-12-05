// esindex 把 MySQL 里的物料全量导进 ES（4-9）。第一次上 ES、改了 mapping、ES 数据丢了，都用它重建。
// 平时物料新建、修改，走 Kafka 的 material.changed 增量同步，不用跑它。
//
//	go run ./cmd/esindex          // 删掉旧索引，按 mapping 重建，再一批 2000 条导进去
//	go run ./cmd/esindex -if-empty  // ES 里已有数据就跳过（compose 的 init 用）
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/logger"
	"procurement/internal/model"
	"procurement/internal/search"
)

const batch = 2000

func main() {
	if err := run(); err != nil {
		slog.Error("esindex 失败", "err", err)
		os.Exit(1)
	}
}

// -if-empty：ES 里已经有物料就什么都不做（一键启动的 init 用）；不加就是删掉重建
var ifEmpty = flag.Bool("if-empty", false, "ES 里已有数据就跳过")

func run() error {
	flag.Parse()
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	cfg.MySQL.SQLLog = false
	log, err := logger.New("warn", cfg.Log.Format)
	if err != nil {
		return err
	}
	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	ctx := context.Background()
	es := search.New(cfg.ES.Addr, cfg.ES.Index)
	es.SetTimeout(time.Minute)
	// 4-10：一键启动每次 up 都会跑 init，ES 里已经有数据就不重建（10 万条要 10 秒，重建期间搜不到）
	if *ifEmpty {
		n, err := es.Count(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			fmt.Printf("ES 里已有 %d 条物料，跳过导入\n", n)
			return nil
		}
	}
	if err := es.DropIndex(ctx); err != nil {
		return err
	}
	if err := es.EnsureIndex(ctx); err != nil {
		return err
	}

	start := time.Now()
	var lastID uint64
	n := 0
	for {
		// 按 id 往后翻（WHERE id > 上一批最后一个），比 OFFSET 翻页快：OFFSET 越往后要跳过的行越多
		var list []model.Material
		if err := gdb.WithContext(ctx).Where("id > ?", lastID).Order("id").Limit(batch).Find(&list).Error; err != nil {
			return err
		}
		if len(list) == 0 {
			break
		}
		if err := es.Bulk(ctx, list); err != nil {
			return err
		}
		lastID = list[len(list)-1].ID
		n += len(list)
	}
	if err := es.Refresh(ctx); err != nil {
		return err
	}
	fmt.Printf("导入 %d 条物料，用时 %v\n", n, time.Since(start).Round(time.Millisecond))
	return nil
}
