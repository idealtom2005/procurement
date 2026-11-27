package db

import (
	"fmt"
	"log/slog"

	mysqldrv "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"procurement/internal/config"
)

// Naming 是表名规则：结构体 User 对应表 user（单数）。导出出来给测试检查。
var Naming = schema.NamingStrategy{SingularTable: true}

// Open 连接 MySQL、设置连接池，SQL 日志交给传进来的 slog.Logger。
//
// 表结构以 migrations/*.sql 为准，这里不调用 AutoMigrate：
// 建表、加索引是要人审过的变更，不应该在程序启动时偷偷发生。
func Open(cfg config.MySQLConfig, log *slog.Logger) (*gorm.DB, error) {
	// MySQL 驱动自己用标准库 log 打连接错误（格式是 "[mysql] 2026/11/21 ..."）。
	// slog.NewLogLogger 把 slog 包装成一个 *log.Logger，驱动的日志就也走 slog，级别记为 WARN
	_ = mysqldrv.SetLogger(slog.NewLogLogger(log.Handler(), slog.LevelWarn))

	level := logger.Warn // 只打慢查询和出错的 SQL
	if cfg.SQLLog {
		level = logger.Info // 每条 SQL 都打，线上要关
	}

	gdb, err := gorm.Open(mysql.Open(cfg.DSN), &gorm.Config{
		// 结构体 User 默认对应表 users（复数），我们的表是单数 user
		NamingStrategy: Naming,
		// GORM 自带的 slog 适配：SQL 日志和业务日志走同一个 Handler，格式一致
		Logger: logger.NewSlogLogger(log, logger.Config{
			SlowThreshold:             cfg.SlowThreshold,
			LogLevel:                  level,
			IgnoreRecordNotFoundError: true, // 查不到是正常业务情况，不当成错误打
			// 日志里只打 VALUES (?,?,?)，不把参数值填回去（4-2）：参数里有手机号、密码哈希。
			// 出错和慢查询不管什么级别都会打，所以这一条线上也必须开。排查靠 request_id 找到同一请求的访问日志
			ParameterizedQueries: true,
		}),
	})
	if err != nil {
		// gorm.Open 默认会 Ping 一次，MySQL 没起来就在这里报错
		return nil, fmt.Errorf("连接 MySQL: %w", err)
	}

	sqlDB, err := gdb.DB() // 取出底层的 *sql.DB，连接池设置在它上面
	if err != nil {
		return nil, fmt.Errorf("取底层 sql.DB: %w", err)
	}
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)

	return gdb, nil
}
