// esindex 把 MySQL 里的物料全量导进 ES（4-9）。第一次上 ES、改了 mapping、ES 数据丢了，都用它重建。
// 平时物料新建、修改，走 Kafka 的 material.changed 增量同步，不用跑它。
//
//	go run ./cmd/esindex          // 删掉旧索引，按 mapping 重建，再一批 2000 条导进去
package main

import (
	"context"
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

func run() error {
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
