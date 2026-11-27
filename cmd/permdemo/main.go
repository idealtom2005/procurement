// permdemo 是 4-2 的对比实验：谁能看到哪张单、管理员能不能审批、SQL 注入、日志里有没有敏感信息。
//
//	go run ./cmd/permdemo
//
// 改之前和改之后都跑它，对比输出。用的是和 cmd/server 同一套路由和中间件（app.New）。
// 每个请求打印"实际状态码 / 应该是"，不一样的标 ✗。只新建单据，不清空已有数据。
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
	"procurement/internal/model"
)

// out 是真正的终端。os.Stdout 下面会被换成管道，用来收集服务端日志。
var out = os.Stdout

func say(format string, a ...any) { fmt.Fprintf(out, format+"\n", a...) }

func main() {
	if err := run(); err != nil {
		say("✗ %v", err)
		os.Exit(1)
	}
}

func run() error {
	// 把 os.Stdout 换成管道的写端：logger.New 往 os.Stdout 写，日志就进了管道，后面再从读端拿出来搜
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	os.Stdout = pw
	logs := make(chan []byte)
	go func() { b, _ := io.ReadAll(pr); logs <- b }() // 一边写一边读，不然管道满了写的一方会卡住

	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	cfg.MySQL.SQLLog = true // 和开发环境一样：每条 SQL 都打
	cfg.Server.Mode = gin.ReleaseMode
	gin.DefaultWriter = io.Discard
	log, err := logger.New("info", "text")
	if err != nil {
		return err
	}
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := devdata.SeedUsers(ctx, gdb, devdata.DevPassword); err != nil {
		return err
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		return err
	}
	var keyboard uint64
	gdb.Raw("SELECT id FROM material WHERE code = 'M002'").Scan(&keyboard)

	srv := httptest.NewServer(app.New(cfg, gdb))
	defer srv.Close()
	c := &client{base: srv.URL + "/api/v1", tokens: map[string]string{}}
	for _, u := range []string{"zhangsan", "zhengshi", "lisi", "wangwu", "chenqi", "admin"} {
		if err := c.login(u); err != nil {
			return err
		}
	}

	// 准备两张单：张三的 A（2 个键盘 400 元，提交后只审 1 级），郑十的 B（1 个键盘，草稿）
	item := func(n int) map[string]any {
		return map[string]any{"title": "键盘", "items": []map[string]any{{"material_id": keyboard, "quantity": n}}}
	}
	a := c.createPR("zhangsan", item(2))
	c.do("zhangsan", "POST", fmt.Sprintf("/purchase-requests/%d/submit", a), nil)
	b := c.createPR("zhengshi", item(1))
	if a == 0 || b == 0 {
		return fmt.Errorf("建单失败")
	}

	say("\n========== 1. 改网址里的 id，能看到谁的单 ==========")
	say("A = 张三的申请（%d，400 元，审批中，只审 1 级）  B = 郑十的申请（%d，草稿）", a, b)
	check := func(who, name, method, path string, body any, want int) {
		st, resp := c.do(who, method, path, body)
		mark := "✓"
		if st != want {
			mark = "✗"
		}
		say("  %s %-34s 实际 %d  应该 %d  %s", mark, name, st, want, short(resp))
	}
	check("zhangsan", "张三 看自己的 A", "GET", fmt.Sprintf("/purchase-requests/%d", a), nil, 200)
	check("zhangsan", "张三 看郑十的 B", "GET", fmt.Sprintf("/purchase-requests/%d", b), nil, 404)
	check("zhangsan", "张三 看不存在的 999999", "GET", "/purchase-requests/999999", nil, 404)
	check("lisi", "李四（1 级）看 A，轮到过他", "GET", fmt.Sprintf("/purchase-requests/%d", a), nil, 200)
	check("wangwu", "王五（2 级）看 A，从没轮到他", "GET", fmt.Sprintf("/purchase-requests/%d", a), nil, 404)
	check("chenqi", "陈七（采购员）看草稿 B", "GET", fmt.Sprintf("/purchase-requests/%d", b), nil, 404)
	check("admin", "管理员 看 B", "GET", fmt.Sprintf("/purchase-requests/%d", b), nil, 200)

	say("\n========== 2. 管理员审批 ==========")
	check("admin", "管理员 审批 A", "POST", fmt.Sprintf("/purchase-requests/%d/approve", a), map[string]any{}, 403)

	say("\n========== 3. SQL 注入 ==========")
	attack := "zhangsan' OR '1'='1"
	st, resp := c.post("", "/auth/login", map[string]any{"username": attack, "password": "x"})
	say("  用户名填 %q 登录：%d %s", attack, st, short(resp))
	var users []model.User
	gdb.Raw("SELECT * FROM user WHERE username = '" + attack + "'").Scan(&users) // 反面教材：自己拼字符串
	say("  如果自己拼 SQL：\"... WHERE username = '\" + 输入 + \"'\"  → 查出 %d 个用户", len(users))
	users = nil
	gdb.Raw("SELECT * FROM user WHERE username = ?", attack).Scan(&users) // 项目里的写法：占位符
	say("  用占位符：\"... WHERE username = ?\", 输入            → 查出 %d 个用户", len(users))

	// 模拟有人手滑，把手机号直接写进日志
	slog.InfoContext(ctx, "新供应商联系人", "contact_name", "刘经理", "contact_phone", "13800000000")

	say("\n========== 4. 日志里有没有敏感信息 ==========")
	_ = pw.Close()
	all := <-logs
	for _, k := range []struct{ name, needle string }{
		{"手机号 13800000000", "13800000000"},
		{"密码哈希 $2a$", "$2a$"},
		{"JWT（eyJ 开头）", "eyJ"},
		{"打码后的手机号 138****0000", "138****0000"},
		{"插入供应商的 SQL", "INSERT INTO `supplier`"},
	} {
		var hits []string
		sc := bufio.NewScanner(bytes.NewReader(all))
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if strings.Contains(sc.Text(), k.needle) {
				hits = append(hits, sc.Text())
			}
		}
		say("  %s：%d 行", k.name, len(hits))
		for i, h := range hits {
			if i == 2 {
				say("    ……")
				break
			}
			say("    %s", cut(h, 260))
		}
	}
	say("\n（全部日志 %d 行）", bytes.Count(all, []byte("\n")))
	return nil
}

type client struct {
	base   string
	tokens map[string]string
}

func (c *client) login(u string) error {
	st, resp := c.post("", "/auth/login", map[string]any{"username": u, "password": devdata.DevPassword})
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
	_, resp := c.post(who, "/purchase-requests", body)
	var r struct {
		Data struct {
			ID uint64 `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(resp, &r)
	return r.Data.ID
}

func (c *client) post(who, path string, body any) (int, []byte) { return c.do(who, "POST", path, body) }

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

// short 只留响应体里的 code 和 msg，详情太长不打。
func short(b []byte) string {
	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if json.Unmarshal(b, &r) != nil {
		return string(b)
	}
	return fmt.Sprintf("code=%d %s", r.Code, r.Msg)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
