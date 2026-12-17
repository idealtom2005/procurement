// mqdemo 是 4-8 的对比实验：申请批准以后要"生成待下单"，这件事放在哪里做。
//
//	go run ./cmd/mqdemo -mode sync     # 改前：生成待下单直接写在审批的事务里
//	go run ./cmd/mqdemo                # 改后：审批事务里只写本地消息表，Kafka 消费者生成待下单
//
// A. 订单表被别的事务锁住（比如月底对账任务锁了一段订单），生成待下单要等锁、等超时。
//
//	看李四点"通过"的结果、耗时、申请状态，以及待下单最后有没有生成。
//
// 只有改后才跑：
//
//	B. Kafka 停了：审批还能不能成功，Kafka 回来以后消息会不会补发。
//	C. 消费者处理完、还没提交 offset 就挂了：同一条消息会再来一次，会不会生成两张待下单。
//
// 实验期间把 innodb_lock_wait_timeout 临时改成 3 秒（默认 50 秒），结束时改回去。
// 只新建单据，不清空已有数据。B 会 docker stop / start t5-kafka-1。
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
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/segmentio/kafka-go"
	"gorm.io/gorm"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/model"
	"procurement/internal/mq"
	"procurement/internal/repository"
	"procurement/internal/service"
)

const (
	rounds      = 10
	lockTimeout = 3               // 秒
	holdAfter   = 4 * time.Second // 改后：李四审批完，锁再多占 4 秒，让消费者至少失败一次
	kafkaName   = "t5-kafka-1"
)

var mode = flag.String("mode", "outbox", "sync：改前，生成待下单在审批事务里；outbox：改后，本地消息表 + Kafka")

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
	log := slog.New(slog.NewTextHandler(io.Discard, nil)) // 预期内的报错日志太多，这里全丢掉，只看本脚本的输出
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	// 全局变量只对之后新建的连接生效：先改，再让连接池里的旧连接全部作废
	if err := gdb.Exec(fmt.Sprintf("SET GLOBAL innodb_lock_wait_timeout = %d", lockTimeout)).Error; err != nil {
		return err
	}
	defer gdb.Exec("SET GLOBAL innodb_lock_wait_timeout = 50")
	sqlDB, _ := gdb.DB()
	sqlDB.SetMaxIdleConns(0)
	sqlDB.SetMaxIdleConns(10)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := devdata.SeedUsers(ctx, gdb, devdata.DevPassword); err != nil {
		return err
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		return err
	}
	var monitor uint64
	gdb.Raw("SELECT id FROM material WHERE code = 'M001'").Scan(&monitor) // 显示器 1500 元

	var opts []app.Option
	if *mode == "sync" {
		opts = append(opts, app.WithOnApproved(app.SyncGenerate))
	}
	srv := httptest.NewServer(app.New(cfg, gdb, opts...))
	defer srv.Close()

	// 改后：和 cmd/server 一样在后台跑投递程序和消费者。消费者的处理函数包一层，数一下调了几次
	var bg *background
	if *mode == "outbox" {
		if err := mq.EnsureTopic(cfg.Kafka.Brokers[0], mq.TopicPRApproved, 3); err != nil {
			return fmt.Errorf("建 topic（Kafka 起了吗？）：%w", err)
		}
		bg = startBackground(ctx, cfg, gdb)
		defer bg.stop()
	}

	c := &client{base: srv.URL + "/api/v1", tokens: map[string]string{}}
	for _, u := range []string{"zhangsan", "lisi"} {
		if err := c.login(u); err != nil {
			return err
		}
	}
	// submittedPR 张三建一张 6 台显示器（9000 元，只审 1 级：李四）的申请并提交
	submittedPR := func() uint64 {
		_, _, resp := c.do("zhangsan", "POST", "/purchase-requests", map[string]any{
			"title": "显示器", "items": []map[string]any{{"material_id": monitor, "quantity": 6}},
		})
		id := dataID(resp)
		c.do("zhangsan", "POST", fmt.Sprintf("/purchase-requests/%d/submit", id), nil)
		return id
	}
	// approve 李四点"通过"，返回结果和耗时
	approve := func(prID uint64) (result, time.Duration) {
		t := time.Now()
		r, _, _ := c.do("lisi", "POST", fmt.Sprintf("/purchase-requests/%d/approve", prID), nil)
		return r, time.Since(t)
	}
	// state 申请状态、这张申请的订单数
	state := func(prID uint64) (string, int64) {
		var st model.PRStatus
		var n int64
		gdb.Raw("SELECT status FROM purchase_request WHERE id = ?", prID).Scan(&st)
		gdb.Raw("SELECT COUNT(*) FROM purchase_order WHERE pr_id = ?", prID).Scan(&n)
		return prStatusName[st], n
	}
	// waitPending 等这几张申请的待下单都生成，最多等 max，返回等了多久、是否都生成了
	waitPending := func(max time.Duration, ids ...uint64) (time.Duration, bool) {
		t := time.Now()
		for time.Since(t) < max {
			var n int64
			gdb.Raw("SELECT COUNT(*) FROM purchase_order WHERE pr_id IN ?", ids).Scan(&n)
			if n == int64(len(ids)) {
				return time.Since(t), true
			}
			time.Sleep(100 * time.Millisecond)
		}
		return time.Since(t), false
	}

	name := map[string]string{"sync": "改前：生成待下单在审批事务里", "outbox": "改后：审批事务里只写本地消息表"}[*mode]
	fmt.Printf("==== %s ====\n", name)

	if bg != nil {
		// 消费者第一次加入消费者组、分到分区要几秒（实测约 5 秒），先批一张热身，不算进结果
		t := time.Now()
		id := submittedPR()
		approve(id)
		waitPending(30*time.Second, id)
		fmt.Printf("（热身：消费者加入消费者组、处理第一条消息用了 %.1fs）\n", time.Since(t).Seconds())
	}

	fmt.Println("\n对照：订单表没被锁，李四点\"通过\"")
	id := submittedPR()
	r, d := approve(id)
	st, n := state(id)
	fmt.Printf("    审批 %s  耗时 %v  申请：%s  当时待下单 %d 张", r, d.Round(time.Millisecond), st, n)
	if bg != nil {
		w, _ := waitPending(10*time.Second, id)
		fmt.Printf("  →  %v 后消费者生成了待下单", w.Round(time.Millisecond))
	}
	fmt.Println()

	fmt.Printf("\nA. 订单表被别的事务锁住时，李四点\"通过\"，共 %d 轮（等锁超时 %d 秒）\n", rounds, lockTimeout)
	if bg == nil {
		fmt.Println("轮  审批      耗时     申请状态  待下单")
	} else {
		fmt.Printf("    改后：审批完锁再占 %v，然后放开，看待下单什么时候生成\n", holdAfter)
		fmt.Println("轮  审批  耗时    申请状态  当时待下单  放锁后生成用时  消费者调用次数")
	}
	failed := 0
	var total time.Duration
	for i := 1; i <= rounds; i++ {
		id := submittedPR()
		unlock, err := lockOrders(gdb)
		if err != nil {
			return err
		}
		calls0 := bg.calls()
		r, d := approve(id)
		st, n := state(id)
		total += d
		if r.status != 200 {
			failed++
		}
		if bg == nil {
			unlock()
			st, n = state(id)
			mark := ""
			if r.status != 200 {
				mark = "  ← 审批失败"
			}
			fmt.Printf("%2d  %-8s  %5.2fs  %-6s  %d%s\n", i, r, d.Seconds(), st, n, mark)
			continue
		}
		time.Sleep(holdAfter)
		unlock()
		w, ok := waitPending(15*time.Second, id)
		gen := fmt.Sprintf("%.2fs", w.Seconds())
		if !ok {
			gen = "没生成"
		}
		fmt.Printf("%2d  %-4s  %4dms  %-6s  %d           %-14s  %d\n", i, r, d.Milliseconds(), st, n, gen, bg.calls()-calls0)
	}
	fmt.Printf("审批失败的轮数：%d / %d，平均耗时 %.2fs\n", failed, rounds, total.Seconds()/rounds)
	if bg == nil {
		return nil
	}

	// ---------- B ----------
	fmt.Println("\nB. Kafka 停了，李四批 3 张申请")
	if err := docker("stop", kafkaName); err != nil {
		return err
	}
	var ids []uint64
	for i := 0; i < 3; i++ {
		id := submittedPR()
		r, d := approve(id)
		st, _ := state(id)
		fmt.Printf("    申请 %d：审批 %s  耗时 %v  申请：%s\n", id, r, d.Round(time.Millisecond), st)
		ids = append(ids, id)
	}
	time.Sleep(2 * time.Second) // 让投递程序试几轮
	var unsent, pending int64
	gdb.Raw("SELECT COUNT(*) FROM outbox_event WHERE status = 0").Scan(&unsent)
	gdb.Raw("SELECT COUNT(*) FROM purchase_order WHERE pr_id IN ?", ids).Scan(&pending)
	fmt.Printf("    2 秒后：本地消息表待发送 %d 条，待下单 %d 张（Kafka 停着，发不出去，消息留在表里）\n", unsent, pending)
	fmt.Println("    docker start Kafka …")
	t0 := time.Now()
	if err := docker("start", kafkaName); err != nil {
		return err
	}
	_, ok := waitPending(90*time.Second, ids...)
	gdb.Raw("SELECT COUNT(*) FROM outbox_event WHERE status = 0").Scan(&unsent)
	gdb.Raw("SELECT COUNT(*) FROM purchase_order WHERE pr_id IN ?", ids).Scan(&pending)
	fmt.Printf("    启动后 %.1fs：本地消息表待发送 %d 条，待下单 %d 张（都生成了：%v）\n", time.Since(t0).Seconds(), unsent, pending, ok)

	// ---------- C ----------
	fmt.Println("\nC. 消费者处理完、还没提交 offset 就挂了，同一条消息再来一次")
	bg.stopConsumer() // 先停掉后台消费者（投递程序还在跑），下面自己用两个消费者演示
	id = submittedPR()
	approve(id)
	for i := 0; i < 50; i++ { // 等投递程序发出去
		var s int8
		gdb.Raw("SELECT status FROM outbox_event WHERE msg_key = ? ORDER BY id DESC LIMIT 1", fmt.Sprint(id)).Scan(&s)
		if s == 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	gen := mq.PRApprovedHandler(newPOService(gdb).GeneratePending)
	for i, commit := range []bool{false, true} {
		rd := kafka.NewReader(kafka.ReaderConfig{Brokers: cfg.Kafka.Brokers, GroupID: cfg.Kafka.Group, Topic: mq.TopicPRApproved})
		fctx, fcancel := context.WithTimeout(ctx, 30*time.Second)
		m, err := rd.FetchMessage(fctx)
		fcancel()
		if err != nil {
			rd.Close()
			return fmt.Errorf("消费者 %d 取消息：%w", i+1, err)
		}
		if err := gen(ctx, m); err != nil {
			rd.Close()
			return err
		}
		_, n := state(id)
		how := "处理完，不提交 offset，直接关掉（模拟挂了）"
		if commit {
			rd.CommitMessages(ctx, m)
			how = "处理完，提交 offset"
		}
		fmt.Printf("    消费者 %d 收到：分区 %d offset %d 内容 %s  →  %s，这张申请的订单 %d 张\n", i+1, m.Partition, m.Offset, m.Value, how, n)
		rd.Close()
	}
	fmt.Println("    同一条消息处理了 2 次，待下单还是 1 张：第二次插入撞 uk_pr_id，GeneratePending 当成已生成过，直接返回")
	return nil
}

// background 是改后在后台跑的投递程序和消费者，calls 数消费者的处理函数调了几次（含失败重试）。
type background struct {
	n          atomic.Int64
	cancel     context.CancelFunc // 停全部
	cancelCons context.CancelFunc // 只停消费者
	wg, wgCons sync.WaitGroup
}

func (b *background) calls() int64 {
	if b == nil {
		return 0
	}
	return b.n.Load()
}

func startBackground(ctx context.Context, cfg *config.Config, gdb *gorm.DB) *background {
	b := &background{}
	ctx, b.cancel = context.WithCancel(ctx)
	h := mq.PRApprovedHandler(newPOService(gdb).GeneratePending)
	consumer := mq.NewConsumer(cfg.Kafka.Brokers, cfg.Kafka.Group, mq.TopicPRApproved,
		func(ctx context.Context, m kafka.Message) error {
			b.n.Add(1)
			return h(ctx, m)
		})
	relay := mq.NewRelay(gdb, mq.NewWriter(cfg.Kafka.Brokers))
	cctx, cancelCons := context.WithCancel(ctx)
	b.cancelCons = cancelCons
	b.wg.Add(1)
	b.wgCons.Add(1)
	go func() { defer b.wg.Done(); relay.Run(ctx) }()
	go func() { defer b.wgCons.Done(); consumer.Run(cctx); consumer.Close() }()
	return b
}

// stopConsumer 只停消费者（C 用：投递程序还要接着发）。可以调多次。
func (b *background) stopConsumer() {
	b.cancelCons()
	b.wgCons.Wait()
}

// stop 全部停掉。
func (b *background) stop() {
	b.stopConsumer()
	b.cancel()
	b.wg.Wait()
}

func newPOService(gdb *gorm.DB) *service.POService {
	return service.NewPOService(gdb, repository.NewPRRepository(gdb), repository.NewPORepository(gdb),
		repository.NewMaterialRepository(gdb), repository.NewSupplierRepository(gdb), repository.NewQuoteRepository(gdb))
}

func docker(args ...string) error {
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker %v：%v %s", args, err, out)
	}
	return nil
}

// lockOrders 模拟"别的事务锁住了订单表的一段"：开一个事务，对 pr_id 比现有都大的范围加 FOR UPDATE。
// 现有订单里没有这样的行，锁住的是唯一索引 uk_pr_id 末尾的间隙（gap lock），之后插入新 pr_id 的订单都要等它。
// 返回的函数回滚这个事务、放开锁。
func lockOrders(gdb *gorm.DB) (func(), error) {
	tx := gdb.Begin()
	var dummy []uint64
	if err := tx.Raw("SELECT id FROM purchase_order WHERE pr_id > (SELECT m FROM (SELECT IFNULL(MAX(pr_id), 0) m FROM purchase_order) t) FOR UPDATE").
		Scan(&dummy).Error; err != nil {
		tx.Rollback()
		return nil, err
	}
	return func() { tx.Rollback() }, nil
}

var prStatusName = map[model.PRStatus]string{
	model.PRDraft: "草稿", model.PRApproving: "审批中", model.PRApproved: "已批准",
	model.PRRejected: "已驳回", model.PRCancelled: "已撤回", model.PROrdered: "已下单",
}

// result 是一次请求的 HTTP 状态码和业务码，打印成 "500/50000" 这样。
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

// do 发一个请求，返回结果、出错时的 message、原始响应体。
func (c *client) do(who, method, path string, body any) (result, string, []byte) {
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
