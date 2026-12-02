// idxdemo 是 4-5 的对比实验：数据多了以后，列表接口有多慢、SQL 走没走索引。
//
//	go run ./cmd/bulkdata   // 先造 10 万张单
//	go run ./cmd/idxdemo
//
// 加索引前、加索引后各跑一次，对比输出。用的是和 cmd/server 同一套路由（app.New）。
// 每个接口连续请求 20 次取中位数；再对它背后的 SQL 跑 EXPLAIN，打印 type、key、rows、Extra。
// 只读，不改数据。
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
)

const rounds = 20

func main() {
	if err := run(); err != nil {
		fmt.Println("✗", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	cfg.MySQL.SQLLog = false
	cfg.MySQL.SlowThreshold = time.Hour // 不打慢 SQL 警告，耗时由这里自己量
	cfg.Server.Mode = gin.ReleaseMode
	gin.DefaultWriter = io.Discard
	log, err := logger.New("error", "text") // 访问日志是 info，这里不打
	if err != nil {
		return err
	}
	slog.SetDefault(log)
	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}

	srv := httptest.NewServer(app.New(cfg, gdb))
	defer srv.Close()
	base := srv.URL + "/api/v1"

	var zsID uint64
	gdb.Raw("SELECT id FROM user WHERE username = 'zhangsan'").Scan(&zsID)
	var n int64
	gdb.Raw("SELECT COUNT(*) FROM purchase_request").Scan(&n)
	fmt.Printf("purchase_request 共 %d 行\n", n)
	printIndexes(gdb)

	cases := []struct {
		name, who, path string
		sqls            []string // 这个接口背后的 SQL（和 repository 生成的一样，参数直接写进去方便 EXPLAIN）
	}{
		{
			name: "张三 我的申请 第 1 页", who: "zhangsan", path: "/purchase-requests?page=1&size=20",
			sqls: []string{
				fmt.Sprintf("SELECT count(*) FROM purchase_request WHERE purchase_request.requester_id = %d", zsID),
				fmt.Sprintf("SELECT * FROM purchase_request WHERE purchase_request.requester_id = %d ORDER BY purchase_request.created_at DESC, purchase_request.id DESC LIMIT 20", zsID),
			},
		},
		{
			// 审批人的列表：数据权限是 EXISTS 子查询（流转到过我这个级别的单），王五能看到的单占了将近一半
			name: "王五（2 级）申请列表 第 1 页", who: "wangwu", path: "/purchase-requests?page=1&size=20",
			sqls: []string{
				"SELECT * FROM purchase_request WHERE EXISTS (SELECT 1 FROM approval_record ar WHERE ar.pr_id = purchase_request.id AND ar.required_level = 2 AND ar.status IN (1,2,3)) ORDER BY purchase_request.created_at DESC, purchase_request.id DESC LIMIT 20",
			},
		},
		{
			name: "王五（2 级）待我审批", who: "wangwu", path: "/approvals/todo",
			sqls: []string{
				"SELECT purchase_request.* FROM purchase_request JOIN approval_record ar ON ar.pr_id = purchase_request.id WHERE ar.required_level = 2 AND ar.status = 1 ORDER BY purchase_request.id",
			},
		},
	}

	for _, cs := range cases {
		tok, err := login(base, cs.who)
		if err != nil {
			return err
		}
		var costs []time.Duration
		var status int
		var total float64
		for range rounds {
			t := time.Now()
			st, body, err := get(base+cs.path, tok)
			if err != nil {
				return err
			}
			costs = append(costs, time.Since(t))
			status = st
			var r struct {
				Data struct {
					Total float64 `json:"total"`
				} `json:"data"`
			}
			_ = json.Unmarshal(body, &r)
			total = r.Data.Total
		}
		slices.Sort(costs)
		fmt.Printf("\n========== %s：GET %s ==========\n", cs.name, cs.path)
		fmt.Printf("  状态码 %d  total=%.0f  %d 次请求中位数 %v（最快 %v，最慢 %v）\n",
			status, total, rounds, costs[rounds/2].Round(10*time.Microsecond),
			costs[0].Round(10*time.Microsecond), costs[rounds-1].Round(10*time.Microsecond))
		for _, s := range cs.sqls {
			explain(gdb, s)
		}
	}
	return nil
}

// printIndexes 打印两张表现在有哪些索引（联合索引的列按顺序拼起来）。
func printIndexes(gdb *gorm.DB) {
	var rows []struct {
		Table, Name, Cols string
	}
	gdb.Raw(`SELECT TABLE_NAME AS ` + "`table`" + `, INDEX_NAME AS name,
		GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX) AS cols
		FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME IN ('purchase_request', 'approval_record')
		GROUP BY TABLE_NAME, INDEX_NAME ORDER BY TABLE_NAME DESC, INDEX_NAME`).Scan(&rows)
	fmt.Println("现在的索引：")
	for _, r := range rows {
		fmt.Printf("  %-17s %-22s (%s)\n", r.Table, r.Name, r.Cols)
	}
}

// explain 打印一条 SQL 的执行计划里最关键的几列。
func explain(gdb *gorm.DB, sql string) {
	var rows []map[string]any
	gdb.Raw("EXPLAIN " + sql).Scan(&rows)
	fmt.Printf("  SQL: %s\n", sql)
	fmt.Printf("    %-16s %-6s %-22s %-8s %s\n", "table", "type", "key", "rows", "Extra")
	for _, r := range rows {
		fmt.Printf("    %-16v %-6v %-22v %-8v %v\n", str(r["table"]), str(r["type"]), str(r["key"]), str(r["rows"]), str(r["Extra"]))
	}
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func login(base, user string) (string, error) {
	b, _ := json.Marshal(map[string]string{"username": user, "password": devdata.DevPassword})
	resp, err := http.Post(base+"/auth/login", "application/json", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var r struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || r.Data.Token == "" {
		return "", fmt.Errorf("%s 登录失败: %v", user, err)
	}
	return r.Data.Token, nil
}

func get(url, token string) (int, []byte, error) {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}
