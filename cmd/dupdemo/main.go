// dupdemo 是 4-7 的对比实验：同一个操作同时来两次，会不会做两遍。
//
//	go run ./cmd/dupdemo              # 现状：唯一索引 uk_pr_id、CHECK 约束都在
//	go run ./cmd/dupdemo -nouk        # 临时删掉 uk_pr_id，看两次下单
//	go run ./cmd/dupdemo -nocheck     # 临时删掉 ck_po_item_qty，看两次收货
//
// A. 下单：陈七对同一张已批准的申请同时发两次"下单"。
// B. 收货：订单 6 台显示器，张三同时提交两次"收 4 台"（4 + 4 > 6）。
// C. 连点：张三收到 2 台，同一个页面连点两下"确认收货 2 台"（两次带同一个 Idempotency-Key）。
// 删掉的约束在结束时加回去；加回去之前会先把本次造出来的重复订单删掉、超收的行改回 quantity。
// 只新建单据，不清空已有数据。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
)

const rounds = 10

var (
	noUK    = flag.Bool("nouk", false, "临时删掉 purchase_order.uk_pr_id")
	noCheck = flag.Bool("nocheck", false, "临时删掉 po_item 的 CHECK 约束 ck_po_item_qty")
)

func main() {
	flag.Parse()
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
	log := slog.New(slog.NewTextHandler(io.Discard, nil)) // 预期内的 409、500 日志太多，这里全丢掉，只看本脚本的输出
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := devdata.SeedUsers(ctx, gdb, devdata.DevPassword); err != nil {
		return err
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		return err
	}
	var monitor, sup uint64
	gdb.Raw("SELECT id FROM material WHERE code = 'M001'").Scan(&monitor) // 显示器 1500 元
	gdb.Raw("SELECT id FROM supplier WHERE code = 'S001'").Scan(&sup)     // 华信电子，已准入

	var prIDs []uint64 // 本次建的申请，结束时用来清理重复订单
	if *noUK {
		if err := gdb.Exec("ALTER TABLE purchase_order DROP INDEX uk_pr_id").Error; err != nil {
			return err
		}
		fmt.Println("（已临时删掉 uk_pr_id）")
		defer restoreUK(gdb, &prIDs)
	}
	if *noCheck {
		if err := gdb.Exec("ALTER TABLE po_item DROP CHECK ck_po_item_qty").Error; err != nil {
			return err
		}
		fmt.Println("（已临时删掉 ck_po_item_qty）")
		defer restoreCheck(gdb)
	}

	srv := httptest.NewServer(app.New(cfg, gdb))
	defer srv.Close()
	c := &client{base: srv.URL + "/api/v1", tokens: map[string]string{}}
	for _, u := range []string{"zhangsan", "lisi", "chenqi"} {
		if err := c.login(u); err != nil {
			return err
		}
	}
	// approvedPR 建一张 6 台显示器（9000 元，只审 1 级）的申请，提交、李四通过
	approvedPR := func() uint64 {
		_, _, resp := c.do("zhangsan", "POST", "/purchase-requests", map[string]any{
			"title": "显示器", "items": []map[string]any{{"material_id": monitor, "quantity": 6}},
		})
		id := dataID(resp)
		c.do("zhangsan", "POST", fmt.Sprintf("/purchase-requests/%d/submit", id), nil)
		c.do("lisi", "POST", fmt.Sprintf("/purchase-requests/%d/approve", id), nil)
		prIDs = append(prIDs, id)
		return id
	}
	poBody := func(prID uint64) map[string]any {
		return map[string]any{"pr_id": prID, "supplier_id": sup,
			"items": []map[string]any{{"material_id": monitor, "unit_price": "1500"}}}
	}

	fmt.Printf("\nA. 陈七对同一张已批准的申请同时点两次\"下单\"，共 %d 轮\n", rounds)
	fmt.Println("轮  第一次      第二次      这张申请的订单数")
	twoPO := 0
	for i := 1; i <= rounds; i++ {
		prID := approvedPR()
		r := together(func() result { r, _, _ := c.do("chenqi", "POST", "/purchase-orders", poBody(prID)); return r })
		var n int64
		gdb.Raw("SELECT COUNT(*) FROM purchase_order WHERE pr_id = ?", prID).Scan(&n)
		mark := ""
		if n > 1 {
			twoPO++
			mark = "  ← 两张订单"
		}
		fmt.Printf("%2d  %-10s  %-10s  %d%s\n", i, r[0], r[1], n, mark)
	}
	fmt.Printf("出了两张订单的轮数：%d / %d\n", twoPO, rounds)

	// receiveTwice 新下一张 6 台的订单，两个 goroutine 同时提交"收 qty 台"。
	// sameKey 为 true 时两次带同一个 Idempotency-Key（模拟同一个页面连点两下）。
	// 返回两次的结果、已收数量、订单状态；sameKey 时还会在两次都返回以后用同一个键再发一次（模拟前端超时重试），返回它的结果。
	receiveTwice := func(qty int, sameKey bool) ([2]result, uint32, int, string) {
		_, _, resp := c.do("chenqi", "POST", "/purchase-orders", poBody(approvedPR()))
		poID := dataID(resp)
		var itemID uint64
		gdb.Raw("SELECT id FROM po_item WHERE po_id = ?", poID).Scan(&itemID)
		body := map[string]any{"items": []map[string]any{{"po_item_id": itemID, "quantity": qty}}}
		key := ""
		if sameKey {
			key = fmt.Sprintf("demo-%d-%d", poID, time.Now().UnixNano())
		}
		r := together(func() result {
			r, _, _ := c.do("zhangsan", "POST", fmt.Sprintf("/purchase-orders/%d/receipts", poID), body, key)
			return r
		})
		again := ""
		if sameKey {
			r3, _, b := c.do("zhangsan", "POST", fmt.Sprintf("/purchase-orders/%d/receipts", poID), body, key)
			again = fmt.Sprintf("%s 收货单 %d", r3, dataID(b))
		}
		var got uint32
		var st int
		gdb.Raw("SELECT received_qty FROM po_item WHERE id = ?", itemID).Scan(&got)
		gdb.Raw("SELECT status FROM purchase_order WHERE id = ?", poID).Scan(&st)
		return r, got, st, again
	}
	stName := map[int]string{1: "待收货", 2: "部分收货", 3: "已收齐"}

	fmt.Printf("\nB. 订单 6 台显示器，张三同时提交两次\"收 4 台\"（4 + 4 > 6），共 %d 轮\n", rounds)
	fmt.Println("轮  第一次      第二次      已收  订单状态")
	over := 0
	for i := 1; i <= rounds; i++ {
		r, got, st, _ := receiveTwice(4, false)
		mark := ""
		if got > 6 {
			over++
			mark = "  ← 收超了"
		}
		fmt.Printf("%2d  %-10s  %-10s  %d/6   %s%s\n", i, r[0], r[1], got, stName[st], mark)
	}
	fmt.Printf("收超了的轮数：%d / %d\n", over, rounds)

	fmt.Printf("\nC. 张三实际收到 2 台，在同一个页面连点两下\"确认收货 2 台\"（两次请求带同一个 Idempotency-Key），共 %d 轮\n", rounds)
	fmt.Println("轮  第一次      第二次      已收  订单状态  过一会儿同一个键再发一次")
	twice := 0
	for i := 1; i <= rounds; i++ {
		r, got, st, again := receiveTwice(2, true)
		mark := ""
		if got != 2 {
			twice++
			mark = "  ← 记了两遍"
		}
		fmt.Printf("%2d  %-10s  %-10s  %d/6   %s  %s%s\n", i, r[0], r[1], got, stName[st], again, mark)
	}
	fmt.Printf("记了两遍的轮数：%d / %d（应该是 0：同一次操作只算一次）\n", twice, rounds)
	return nil
}

// together 让两个 goroutine 先等在 start 上，close(start) 后同时发出同一个请求。
func together(f func() result) [2]result {
	var out [2]result
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			out[i] = f() // 两个 goroutine 写数组的不同下标，不算数据竞争
		}()
	}
	close(start)
	wg.Wait()
	return out
}

func restoreUK(gdb *gorm.DB, prIDs *[]uint64) {
	// 每张申请只留最早的那张订单，其余（连同明细）删掉，否则唯一索引加不回去
	gdb.Exec(`DELETE pi FROM po_item pi JOIN purchase_order po ON po.id = pi.po_id
		WHERE po.pr_id IN ? AND po.id > (SELECT m FROM (SELECT MIN(id) m FROM purchase_order WHERE pr_id = po.pr_id) t)`, *prIDs)
	gdb.Exec(`DELETE po FROM purchase_order po
		JOIN (SELECT pr_id, MIN(id) m FROM purchase_order WHERE pr_id IN ? GROUP BY pr_id) t ON t.pr_id = po.pr_id
		WHERE po.id > t.m`, *prIDs)
	err := gdb.Exec("ALTER TABLE purchase_order ADD UNIQUE KEY uk_pr_id (pr_id) COMMENT '一张申请只能生成一张订单：重复下单的最后一道防线（4-7 幂等、4-8 消费幂等都靠它）'").Error
	fmt.Println("（uk_pr_id 已加回）", errText(err))
}

func restoreCheck(gdb *gorm.DB) {
	gdb.Exec("UPDATE po_item SET received_qty = quantity WHERE received_qty > quantity") // 实验收超的行改回来
	err := gdb.Exec("ALTER TABLE po_item ADD CONSTRAINT ck_po_item_qty CHECK (received_qty <= quantity AND invoiced_qty <= received_qty)").Error
	fmt.Println("（ck_po_item_qty 已加回）", errText(err))
}

func errText(err error) string {
	if err != nil {
		return "✗ " + err.Error()
	}
	return ""
}

// result 是一次请求的 HTTP 状态码和业务码，打印成 "409/40900" 这样。
type result struct {
	status, code int
}

func (r result) String() string {
	if r.status == 200 {
		return "200"
	}
	return fmt.Sprintf("%d/%d", r.status, r.code)
}

type client struct {
	base   string
	tokens map[string]string
}

func (c *client) login(u string) error {
	r, _, resp := c.do("", "POST", "/auth/login", map[string]any{"username": u, "password": devdata.DevPassword})
	var v struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if r.status != 200 || json.Unmarshal(resp, &v) != nil {
		return fmt.Errorf("%s 登录失败：%d %s", u, r.status, resp)
	}
	c.tokens[u] = v.Data.Token
	return nil
}

func dataID(resp []byte) uint64 {
	var v struct {
		Data struct {
			ID uint64 `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(resp, &v)
	return v.Data.ID
}

// do 发一个请求，返回结果、出错时的 message、原始响应体。idemKey 可选，非空时带上 Idempotency-Key 请求头。
func (c *client) do(who, method, path string, body any, idemKey ...string) (result, string, []byte) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if len(idemKey) > 0 && idemKey[0] != "" {
		req.Header.Set("Idempotency-Key", idemKey[0])
	}
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+c.tokens[who])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return result{}, err.Error(), nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var v struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(b, &v)
	return result{resp.StatusCode, v.Code}, v.Message, b
}
