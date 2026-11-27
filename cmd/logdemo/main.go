// logdemo 是 4-1 的对比实验：让系统出两种"非业务错误"，看前端拿到什么、日志里能不能对上是哪个请求。
//
//	go run ./cmd/logdemo
//
// 1. 数据库断了：张三、李四同时查同一张申请，李四同时看待办，三个请求都失败。
// 2. 代码 panic：一个故意写错的接口（只在这个实验里注册）。
//
// 改之前和改之后都跑它，对比输出。用的是和 cmd/server 同一套路由和中间件（app.New）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"log/slog"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
)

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
	cfg.MySQL.SQLLog = false          // 只打出错和慢的 SQL
	cfg.Server.Mode = gin.ReleaseMode // 不打印路由表
	log, err := logger.New("info", "text")
	if err != nil {
		return err
	}
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := devdata.SeedUsers(ctx, gdb, devdata.DevPassword); err != nil {
		return err
	}

	r := app.New(cfg, gdb)
	// 故意写错的接口：往 nil map 里写，运行时 panic。只在实验里注册，线上没有
	r.GET("/api/v1/debug/panic", func(c *gin.Context) {
		var m map[string]int
		m["x"] = 1
	})
	srv := httptest.NewServer(r)
	defer srv.Close()

	tokens := map[string]string{}
	for _, u := range []string{"zhangsan", "lisi"} {
		tok, err := login(srv.URL, u)
		if err != nil {
			return err
		}
		tokens[u] = tok
	}

	fmt.Println("\n========== 1. 数据库断了，三个请求同时进来 ==========")
	fmt.Println("---------- 服务端日志 ----------")
	sqlDB, _ := gdb.DB()
	_ = sqlDB.Close() // 模拟 MySQL 挂了：之后每条 SQL 都报 "sql: database is closed"

	reqs := []struct{ who, path string }{
		{"zhangsan", "/api/v1/purchase-requests/1"},
		{"lisi", "/api/v1/purchase-requests/1"},
		{"lisi", "/api/v1/approvals/todo"},
	}
	results := make([]string, len(reqs))
	var wg sync.WaitGroup
	for i, q := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = q.who + " GET " + q.path + "\n    " + get(srv.URL+q.path, tokens[q.who])
		}()
	}
	wg.Wait()
	fmt.Println("---------- 前端看到的 ----------")
	for _, s := range results {
		fmt.Println("  " + s)
	}

	fmt.Println("\n========== 2. 代码 panic ==========")
	fmt.Println("---------- 服务端日志 ----------")
	res := get(srv.URL+"/api/v1/debug/panic", tokens["zhangsan"])
	fmt.Println("---------- 前端看到的 ----------")
	fmt.Println("  zhangsan GET /api/v1/debug/panic\n    " + res)
	return nil
}

func login(base, username string) (string, error) {
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, devdata.DevPassword)
	resp, err := http.Post(base+"/api/v1/auth/login", "application/json", strings.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Data.Token == "" {
		return "", fmt.Errorf("%s 登录失败", username)
	}
	return out.Data.Token, nil
}

// get 发请求，返回"状态码、响应头 X-Request-ID、响应体"，给人看。
func get(url, token string) string {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "请求失败: " + err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	rid := resp.Header.Get("X-Request-ID")
	if rid == "" {
		rid = "（没有）"
	}
	body := string(b)
	if body == "" {
		body = "（空）"
	}
	return fmt.Sprintf("状态码 %d  X-Request-ID: %s  响应体: %s", resp.StatusCode, rid, body)
}
