// concdemo 是 4-3 的对比实验：李四和周八（都是 1 级）同时审批同一张单，会怎样。
//
//	go run ./cmd/concdemo
//
// 每一轮新建一张 3 万元的申请（要审 1、2 两级）并提交，然后两个 goroutine 同时发"通过"。
// 改之前和改之后都跑它，对比输出。用的是和 cmd/server 同一套路由和中间件（app.New）。
// 只新建单据，不清空已有数据。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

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
	cfg.Server.Mode = gin.ReleaseMode
	gin.DefaultWriter = io.Discard
	log, err := logger.New("error", "text") // 只看本脚本的输出
	if err != nil {
		return err
	}
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := devdata.SeedUsers(ctx, gdb, devdata.DevPassword); err != nil {
		return err
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		return err
	}
	var monitor uint64
	gdb.Raw("SELECT id FROM material WHERE code = 'M001'").Scan(&monitor) // 显示器 1500 元

	srv := httptest.NewServer(app.New(cfg, gdb))
	defer srv.Close()
	c := &client{base: srv.URL + "/api/v1", tokens: map[string]string{}}
	for _, u := range []string{"zhangsan", "lisi", "zhouba"} {
		if err := c.login(u); err != nil {
			return err
		}
	}

	fmt.Printf("每轮：张三提交一张 3 万元的申请（审 1、2 两级），李四和周八同时点\"通过\"。共 %d 轮。\n\n", rounds)
	fmt.Println("轮  李四  周八  第1步记的审批人  version  当前步")
	bothOK := 0
	for i := 1; i <= rounds; i++ {
		id := c.createPR("zhangsan", map[string]any{
			"title": "显示器", "items": []map[string]any{{"material_id": monitor, "quantity": 20}},
		})
		if id == 0 {
			return fmt.Errorf("建单失败")
		}
		c.do("zhangsan", "POST", fmt.Sprintf("/purchase-requests/%d/submit", id), nil) // 提交后 version = 1

		// 两个 goroutine 先等在 start 上，close(start) 后同时出发，尽量让两个请求撞在一起
		start := make(chan struct{})
		var wg sync.WaitGroup
		codes := map[string]int{}
		var mu sync.Mutex // codes 是 map，两个 goroutine 同时写要加锁
		for _, who := range []string{"lisi", "zhouba"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				st, _ := c.do(who, "POST", fmt.Sprintf("/purchase-requests/%d/approve", id), map[string]any{"comment": who + " 同意"})
				mu.Lock()
				codes[who] = st
				mu.Unlock()
			}()
		}
		close(start)
		wg.Wait()

		var row struct {
			Approver    string
			Version     uint32
			CurrentStep int8
		}
		gdb.Raw(`SELECT u.real_name AS approver, pr.version, pr.current_step
			FROM purchase_request pr
			JOIN approval_record ar ON ar.pr_id = pr.id AND ar.step_no = 1
			LEFT JOIN user u ON u.id = ar.approver_id
			WHERE pr.id = ?`, id).Scan(&row)
		mark := ""
		if codes["lisi"] == 200 && codes["zhouba"] == 200 {
			bothOK++
			mark = "  ← 两个都成功"
		}
		fmt.Printf("%2d  %d   %d   %-14s  %d        %d%s\n", i, codes["lisi"], codes["zhouba"], row.Approver, row.Version, row.CurrentStep, mark)
	}
	fmt.Printf("\n两个都返回 200 的轮数：%d / %d（应该是 0：同一步只能有一个人审成功，另一个 409）\n", bothOK, rounds)
	fmt.Println("version 应该是 2（提交 +1、第 1 步通过 +1）；是 3 说明第 1 步被\"通过\"了两次")
	return nil
}

type client struct {
	base   string
	tokens map[string]string
}

func (c *client) login(u string) error {
	st, resp := c.do("", "POST", "/auth/login", map[string]any{"username": u, "password": devdata.DevPassword})
	var r struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if st != 200 || json.Unmarshal(resp, &r) != nil {
		return fmt.Errorf("%s 登录失败：%d %s", u, st, resp)
	}
	c.tokens[u] = r.Data.Token
	return nil
}

func (c *client) createPR(who string, body any) uint64 {
	_, resp := c.do(who, "POST", "/purchase-requests", body)
	var r struct {
		Data struct {
			ID uint64 `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(resp, &r)
	return r.Data.ID
}

func (c *client) do(who, method, path string, body any) (int, []byte) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+c.tokens[who])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}
