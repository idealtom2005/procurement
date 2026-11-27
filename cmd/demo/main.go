// demo 一条命令跑完整个采购故事（design.md 1.1 的例子），每一步打印谁做了什么、返回什么。
//
//	go run ./cmd/demo
//
// 它在进程里起一个真实的 HTTP 服务（和 cmd/server 用同一套路由、中间件、service），再像前端一样发请求，
// 所以每个请求都会经过 Auth → Require → handler → service → repository → MySQL。
// 每一步都写了期望的状态码，对不上就停下并退出码 1，所以它也是骨架的冒烟测试。
// 开头会清空所有单据表，只用于本地开发库。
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
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
)

func main() {
	if err := run(); err != nil {
		fmt.Println("\n✗ 演示中断:", err)
		os.Exit(1)
	}
	fmt.Println("\n✓ 演示跑完")
}

func run() error {
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	// 演示时只看业务输出：SQL 日志、访问日志都关掉，只留 WARN 以上
	cfg.MySQL.SQLLog = false
	cfg.Server.Mode = gin.ReleaseMode
	gin.DefaultWriter = io.Discard
	log, err := logger.New("warn", "text")
	if err != nil {
		return err
	}
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	// 演示里故意触发的唯一键冲突会被 GORM 当成错误打出来，混在输出里不好看，演示时整个关掉 SQL 日志
	gdb = gdb.Session(&gorm.Session{Logger: gormlogger.Discard})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	title("0. 准备数据：清空单据，写账号、供应商、物料")
	if err := devdata.ResetDocuments(ctx, gdb); err != nil {
		return err
	}
	if err := devdata.SeedUsers(ctx, gdb, devdata.DevPassword); err != nil {
		return err
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		return err
	}
	var s1, s2 uint64
	gdb.Raw("SELECT id FROM supplier WHERE code = 'S001'").Scan(&s1)
	gdb.Raw("SELECT id FROM supplier WHERE code = 'S002'").Scan(&s2)
	var m1, m2 uint64
	gdb.Raw("SELECT id FROM material WHERE code = 'M001'").Scan(&m1)
	gdb.Raw("SELECT id FROM material WHERE code = 'M002'").Scan(&m2)
	fmt.Println("   9 个账号；华信电子（已准入）、明达办公（待审核）；27 寸显示器 1500、机械键盘 200")

	// httptest.NewServer 在本机随机端口起一个真的 HTTP 服务，演示结束时关掉
	srv := httptest.NewServer(app.New(cfg, gdb))
	defer srv.Close()
	c := &client{base: srv.URL + "/api/v1", tokens: map[string]string{}}

	title("1. 登录")
	for _, u := range []string{"zhangsan", "lisi", "wangwu", "chenqi"} {
		if err := c.login(u); err != nil {
			return err
		}
	}
	if _, err := c.do("孙九（已停用）登录", "", "POST", "/auth/login",
		map[string]any{"username": "sunjiu", "password": devdata.DevPassword}, 403); err != nil {
		return err
	}

	title("2. 张三建申请并提交：20 台显示器 + 20 个键盘")
	pr, err := c.do("张三 建申请", "zhangsan", "POST", "/purchase-requests", map[string]any{
		"title":  "研发部新员工显示器和键盘",
		"reason": "下周入职 20 人",
		"items":  []map[string]any{{"material_id": m1, "quantity": 20}, {"material_id": m2, "quantity": 20}},
	}, 200)
	if err != nil {
		return err
	}
	prID := id(pr)
	fmt.Printf("     单号 %v，总额 %v，状态 %v（草稿）\n", pr["pr_no"], pr["total_amount"], pr["status"])
	if _, err := c.do("李四 替张三提交（审批人没有 pr:create）", "lisi", "POST", path("/purchase-requests/%d/submit", prID), nil, 403); err != nil {
		return err
	}
	if _, err := c.do("张三 提交", "zhangsan", "POST", path("/purchase-requests/%d/submit", prID), nil, 200); err != nil {
		return err
	}
	if err := c.showPR(prID); err != nil {
		return err
	}

	title("3. 两级审批：34000 在 1 万到 5 万之间，李四（1 级）→ 王五（2 级）")
	if _, err := c.do("王五 抢先审（第 1 步要 1 级）", "wangwu", "POST", path("/purchase-requests/%d/approve", prID), nil, 403); err != nil {
		return err
	}
	todo, err := c.do("李四 看待办", "lisi", "GET", "/approvals/todo", nil, 200)
	if err != nil {
		return err
	}
	fmt.Printf("     待我审批 %v 张\n", todo["total"])
	if _, err := c.do("李四 通过", "lisi", "POST", path("/purchase-requests/%d/approve", prID), map[string]any{"comment": "同意，按标准配置"}, 200); err != nil {
		return err
	}
	if _, err := c.do("王五 通过", "wangwu", "POST", path("/purchase-requests/%d/approve", prID), map[string]any{"comment": "预算内"}, 200); err != nil {
		return err
	}
	if _, err := c.do("李四 再点一次通过（已经批完）", "lisi", "POST", path("/purchase-requests/%d/approve", prID), nil, 409); err != nil {
		return err
	}
	if err := c.showPR(prID); err != nil {
		return err
	}

	title("4. 陈七比价下单")
	prices := []map[string]any{{"material_id": m1, "unit_price": "1500"}, {"material_id": m2, "unit_price": "200"}}
	if _, err := c.do("陈七 选明达办公（还没准入）", "chenqi", "POST", "/purchase-orders",
		map[string]any{"pr_id": prID, "supplier_id": s2, "items": prices}, 400); err != nil {
		return err
	}
	po, err := c.do("陈七 选华信电子下单", "chenqi", "POST", "/purchase-orders",
		map[string]any{"pr_id": prID, "supplier_id": s1, "items": prices}, 200)
	if err != nil {
		return err
	}
	poID := id(po)
	items := po["items"].([]any) // JSON 数组解析出来是 []any，再逐个断言成 map
	line1, line2 := id(items[0].(map[string]any)), id(items[1].(map[string]any))
	fmt.Printf("     订单 %v，总额 %v\n", po["po_no"], po["total_amount"])
	if _, err := c.do("陈七 同一张申请再下一次", "chenqi", "POST", "/purchase-orders",
		map[string]any{"pr_id": prID, "supplier_id": s1, "items": prices}, 409); err != nil {
		return err
	}

	title("5. 第一批到货：12 台显示器 + 20 个键盘，张三确认收货")
	recv := func(n1, n2 int) map[string]any {
		var lines []map[string]any
		if n1 > 0 {
			lines = append(lines, map[string]any{"po_item_id": line1, "quantity": n1})
		}
		if n2 > 0 {
			lines = append(lines, map[string]any{"po_item_id": line2, "quantity": n2})
		}
		return map[string]any{"items": lines}
	}
	if _, err := c.do("陈七 想自己收货（职责分离，没有 receipt:confirm）", "chenqi", "POST", path("/purchase-orders/%d/receipts", poID), recv(12, 20), 403); err != nil {
		return err
	}
	if _, err := c.do("张三 收 12 台显示器 + 20 个键盘", "zhangsan", "POST", path("/purchase-orders/%d/receipts", poID), recv(12, 20), 200); err != nil {
		return err
	}
	if _, err := c.do("张三 再收 10 台显示器（12 + 10 > 20）", "zhangsan", "POST", path("/purchase-orders/%d/receipts", poID), recv(10, 0), 409); err != nil {
		return err
	}
	if err := c.showPO(poID); err != nil {
		return err
	}

	title("6. 华信开发票，陈七录入，系统三单匹配")
	invoice := func(no string, n1 int, p1 string, n2 int) map[string]any {
		lines := []map[string]any{{"po_item_id": line1, "quantity": n1, "unit_price": p1}}
		if n2 > 0 {
			lines = append(lines, map[string]any{"po_item_id": line2, "quantity": n2, "unit_price": "200"})
		}
		return map[string]any{"invoice_no": no, "supplier_id": s1, "po_id": poID, "invoice_date": time.Now().Format("2006-01-02"), "items": lines}
	}
	for _, x := range []struct {
		who  string
		body map[string]any
	}{
		{"INV-001：显示器 20 台（只到了 12 台）", invoice("INV-001", 20, "1500", 20)},
		{"INV-002：显示器单价 1550（订单是 1500）", invoice("INV-002", 12, "1550", 20)},
		{"INV-003：显示器 12 × 1500，键盘 20 × 200", invoice("INV-003", 12, "1500", 20)},
	} {
		inv, err := c.do("陈七 录 "+x.who, "chenqi", "POST", "/invoices", x.body, 200)
		if err != nil {
			return err
		}
		fmt.Printf("     匹配结果 %v %s，金额 %v\n", inv["match_status"], matchText(inv), inv["total_amount"])
	}
	if _, err := c.do("陈七 把 INV-003 再录一次", "chenqi", "POST", "/invoices", invoice("INV-003", 12, "1500", 20), 409); err != nil {
		return err
	}
	if err := c.showPO(poID); err != nil {
		return err
	}

	title("7. 剩下 8 台到货，开最后一张发票")
	if _, err := c.do("张三 收 8 台显示器", "zhangsan", "POST", path("/purchase-orders/%d/receipts", poID), recv(8, 0), 200); err != nil {
		return err
	}
	inv, err := c.do("陈七 录 INV-004：显示器 8 × 1500", "chenqi", "POST", "/invoices", invoice("INV-004", 8, "1500", 0), 200)
	if err != nil {
		return err
	}
	fmt.Printf("     匹配结果 %v %s\n", inv["match_status"], matchText(inv))
	return c.showPO(poID)
}

// ---------- 发请求的小工具 ----------

type client struct {
	base   string
	tokens map[string]string // 用户名 → token
}

func (c *client) login(username string) error {
	data, err := c.do(username+" 登录", "", "POST", "/auth/login",
		map[string]any{"username": username, "password": devdata.DevPassword}, 200)
	if err != nil {
		return err
	}
	c.tokens[username] = data["token"].(string)
	return nil
}

// do 以 as 的身份发一个请求（as 为空就不带 token），检查状态码是不是 want，返回响应里的 data。
func (c *client) do(desc, as, method, p string, body any, want int) (map[string]any, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+p, rd)
	req.Header.Set("Content-Type", "application/json")
	if as != "" {
		req.Header.Set("Authorization", "Bearer "+c.tokens[as]) // 和前端一样，自己把 token 写进请求头
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out struct {
		Code int            `json:"code"`
		Msg  string         `json:"msg"`
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("%s: 解析响应: %w", desc, err)
	}
	mark := "✓"
	if resp.StatusCode != want {
		mark = "✗"
	}
	line := fmt.Sprintf("  %s %s %s %s → %d", mark, pad(desc, 46), method, p, resp.StatusCode)
	if out.Code != 0 {
		line += fmt.Sprintf("  %d %s", out.Code, out.Msg)
	}
	fmt.Println(line)
	if resp.StatusCode != want {
		return nil, fmt.Errorf("%s: 期望 %d，实际 %d", desc, want, resp.StatusCode)
	}
	return out.Data, nil
}

func (c *client) showPR(prID uint64) error {
	pr, err := c.do("张三 看申请", "zhangsan", "GET", path("/purchase-requests/%d", prID), nil, 200)
	if err != nil {
		return err
	}
	fmt.Printf("     申请状态 %v %s，当前第 %v 步\n", pr["status"], prStatus[int(pr["status"].(float64))], pr["current_step"])
	for _, a := range pr["approvals"].([]any) {
		r := a.(map[string]any)
		fmt.Printf("       第 %v 步 要 %v 级  状态 %v %-6s 意见：%v\n", r["step_no"], r["required_level"], r["status"],
			approvalStatus[int(r["status"].(float64))], r["comment"])
	}
	return nil
}

func (c *client) showPO(poID uint64) error {
	po, err := c.do("张三 看订单", "zhangsan", "GET", path("/purchase-orders/%d", poID), nil, 200)
	if err != nil {
		return err
	}
	fmt.Printf("     订单状态 %v %s\n", po["status"], poStatus[int(po["status"].(float64))])
	for _, x := range po["items"].([]any) {
		it := x.(map[string]any)
		fmt.Printf("       %s 订 %v  已收 %v  已开票 %v  单价 %v\n", it["material_name"], it["quantity"], it["received_qty"], it["invoiced_qty"], it["unit_price"])
	}
	return nil
}

var (
	prStatus       = map[int]string{1: "草稿", 2: "审批中", 3: "已批准", 4: "已驳回", 5: "已撤回", 6: "已下单"}
	approvalStatus = map[int]string{0: "未轮到", 1: "待审批", 2: "通过", 3: "驳回", 4: "已关闭"}
	poStatus       = map[int]string{1: "待收货", 2: "部分收货", 3: "已收齐", 4: "已完成", 5: "已取消"}
)

func matchText(inv map[string]any) string {
	if inv["match_status"].(float64) == 2 {
		return "匹配通过"
	}
	return "有差异：" + inv["match_note"].(string)
}

// pad 把 s 补空格到显示宽度 w：中文字占两格，fmt 的 %-40s 按字符数算，中文多的行就对不齐
func pad(s string, w int) string {
	n := 0
	for _, r := range s {
		if r > 0x2E80 {
			n += 2
		} else {
			n++
		}
	}
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

func title(s string) { fmt.Println("\n" + s) }

func path(format string, id uint64) string { return fmt.Sprintf(format, id) }

// id 取 JSON 对象里的 id。encoding/json 把数字解析成 float64，转回 uint64。
func id(m map[string]any) uint64 { return uint64(m["id"].(float64)) }
