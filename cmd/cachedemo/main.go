// cachedemo 是 4-6 的对比实验：查供应商详情时，有多少次打到了 MySQL；改名以后读到的是新名字还是旧名字。
//
//	go run ./cmd/cachedemo            // 缓存 10 分钟过期（config.yaml）
//	go run ./cmd/cachedemo -ttl 3s    // 缓存 3 秒过期，看旧值过期后会不会自己变对
//
// 加缓存前、加缓存后各跑一次，对比输出。用的是和 cmd/server 同一套路由（app.New）。
// 用 GORM 的回调数 supplier 表上的 SELECT 次数，就是"打到 MySQL 几次"。
// 会改华信电子的名字，结束时改回来。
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
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
)

const origName = "华信电子"

var dbHits atomic.Int64 // supplier 表上的 SELECT 次数；并发请求会同时加，所以用原子计数
var slowDB atomic.Bool  // 打开后每条 supplier 查询慢 50ms

func main() {
	if err := run(); err != nil {
		fmt.Println("✗", err)
		os.Exit(1)
	}
}

func run() error {
	ttl := flag.Duration("ttl", 0, "缓存过期时间，不填用 config.yaml 的")
	nullTTL := flag.Duration("nullttl", 0, "空值缓存过期时间，不填用 config.yaml 的")
	flag.Parse()
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	if *ttl > 0 {
		cfg.Redis.TTL = *ttl
	}
	if *nullTTL > 0 {
		cfg.Redis.NullTTL = *nullTTL
	}
	cfg.MySQL.SQLLog = false
	cfg.Server.Mode = gin.ReleaseMode
	gin.DefaultWriter = io.Discard
	log, err := logger.New("error", "text")
	if err != nil {
		return err
	}
	slog.SetDefault(log)
	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	// 每条查询执行完，GORM 会依次调用登记过的回调；这里登记一个：查的是 supplier 表就加 1
	err = gdb.Callback().Query().After("gorm:query").Register("cachedemo:count", func(tx *gorm.DB) {
		if tx.Statement.Table == "supplier" {
			dbHits.Add(1)
		}
	})
	if err != nil {
		return err
	}
	// 击穿实验用：slowDB 打开时，每条 supplier 查询先等 50ms，模拟线上库忙、查询慢
	err = gdb.Callback().Query().Before("gorm:query").Register("cachedemo:slow", func(tx *gorm.DB) {
		if slowDB.Load() && tx.Statement.Table == "supplier" {
			time.Sleep(50 * time.Millisecond)
		}
	})
	if err != nil {
		return err
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: cfg.Redis.Addr}) // demo 自己也连 Redis，用来删 key、模拟过期

	srv := httptest.NewServer(app.New(cfg, gdb))
	defer srv.Close()
	base := srv.URL + "/api/v1"
	token, err := login(base, "chenqi")
	if err != nil {
		return err
	}
	var supID uint64
	gdb.Raw("SELECT id FROM supplier WHERE code = 'S001'").Scan(&supID)
	path := fmt.Sprintf("/suppliers/%d", supID)
	key := fmt.Sprintf("supplier:%d", supID)
	rename := func(name string) { gdb.Exec("UPDATE supplier SET name = ? WHERE id = ?", name, supID) }
	// 结束时把名字改回来、删掉缓存（defer：函数返回前执行，后登记的先执行）
	defer rdb.Del(ctx, key)
	defer rename(origName)
	rdb.Del(ctx, key) // 从空缓存开始
	fmt.Println("缓存过期时间", cfg.Redis.TTL)

	fmt.Println("== 1. 连续查 200 次华信电子 ==")
	dbHits.Store(0)
	var cost []time.Duration
	for range 200 {
		start := time.Now()
		if _, _, err := call(base, token, "GET", path, nil); err != nil {
			return err
		}
		cost = append(cost, time.Since(start))
	}
	slices.Sort(cost)
	fmt.Printf("   打到 MySQL %d 次，耗时中位数 %v\n", dbHits.Load(), cost[len(cost)/2].Round(time.Microsecond))

	fmt.Println("== 2. 采购员改名（PUT 接口）后马上读 ==")
	newName := "华信电子（深圳）"
	if st, body, _ := call(base, token, "PUT", path, map[string]any{"name": newName, "contact_name": "刘经理", "contact_phone": "13800000000"}); st != 200 {
		return fmt.Errorf("改名失败 %d %s", st, body)
	}
	var inDB string
	gdb.Raw("SELECT name FROM supplier WHERE id = ?", supID).Scan(&inDB)
	got := getName(base, token, path)
	mark := "✓"
	if got != newName {
		mark = "✗ 读到旧值"
	}
	fmt.Printf("   库里：%s，接口返回：%s  %s\n", inDB, got, mark)
	if got != newName && cfg.Redis.TTL <= 10*time.Second {
		time.Sleep(cfg.Redis.TTL + time.Second)
		fmt.Printf("   等 %v（缓存过期）后再读：%s\n", cfg.Redis.TTL+time.Second, getName(base, token, path))
	}

	fmt.Println("== 2b. 改库和删缓存的两种顺序（用代码把一个读请求排进中间）==")
	reset := func() { rename(origName); rdb.Del(ctx, key); getName(base, token, path) } // 库和缓存都是 华信电子
	reset()
	rdb.Del(ctx, key) // 写：删缓存
	fmt.Printf("   先删后改：删完、改库前进来一个读 → %s（没命中，读库里的旧值，写回缓存）\n", getName(base, token, path))
	rename("华信电子（北京）") // 写：改库
	fmt.Printf("   先删后改：写完后再读 → %s\n", getName(base, token, path))
	reset()
	rename("华信电子（北京）") // 写：改库
	fmt.Printf("   先改后删：改完、删缓存前进来一个读 → %s\n", getName(base, token, path))
	rdb.Del(ctx, key) // 写：删缓存
	fmt.Printf("   先改后删：写完后再读 → %s\n", getName(base, token, path))
	reset()

	fmt.Println("== 3. 查一个不存在的供应商 100 次（穿透）==")
	const ghost = 999999
	ghostPath := fmt.Sprintf("/suppliers/%d", ghost)
	ghostKey := fmt.Sprintf("supplier:%d", ghost)
	rdb.Del(ctx, ghostKey)
	dbHits.Store(0)
	var st int
	for range 100 {
		st, _, _ = call(base, token, "GET", ghostPath, nil)
	}
	fmt.Printf("   打到 MySQL %d 次，状态码 %d\n", dbHits.Load(), st)
	// 接着有人新建了这个 id 的供应商：缓存里还是"不存在"
	gdb.Exec("INSERT INTO supplier (id, code, name, status, created_by) VALUES (?, 'SDEMO', '新供应商', 1, 1)", ghost)
	defer gdb.Exec("DELETE FROM supplier WHERE id = ?", ghost)
	defer rdb.Del(ctx, ghostKey)
	st, _, _ = call(base, token, "GET", ghostPath, nil)
	fmt.Printf("   新建 id=%d 后马上查：%d\n", ghost, st)
	if cfg.Redis.NullTTL <= 10*time.Second {
		time.Sleep(cfg.Redis.NullTTL + time.Second)
		st, _, _ = call(base, token, "GET", ghostPath, nil)
		fmt.Printf("   等 %v（空值过期）后再查：%d\n", cfg.Redis.NullTTL+time.Second, st)
	}

	fmt.Println("== 4. 缓存刚过期，100 个请求同时查华信电子（击穿）==")
	rdb.Del(ctx, key) // 模拟过期
	dbHits.Store(0)
	slowDB.Store(true) // 这条查询要 50ms：第一个请求还没写回缓存，后面的请求已经到了
	start := time.Now()
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() { call(base, token, "GET", path, nil) })
	}
	wg.Wait()
	slowDB.Store(false)
	fmt.Printf("   打到 MySQL %d 次，100 个请求全部返回用了 %v\n", dbHits.Load(), time.Since(start).Round(time.Millisecond))

	fmt.Println("== 5. 两家供应商同时被缓存，各自还剩多少秒过期（雪崩）==")
	var ids []uint64
	gdb.Raw("SELECT id FROM supplier WHERE code IN ('S001', 'S002') ORDER BY id").Scan(&ids)
	for _, id := range ids {
		call(base, token, "GET", fmt.Sprintf("/suppliers/%d", id), nil)
	}
	for _, id := range ids {
		k := fmt.Sprintf("supplier:%d", id)
		fmt.Printf("   %s TTL %v\n", k, rdb.TTL(ctx, k).Val())
		defer rdb.Del(ctx, k)
	}
	return nil
}

func getName(base, token, path string) string {
	_, body, _ := call(base, token, "GET", path, nil)
	var r struct {
		Data struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	json.Unmarshal(body, &r)
	return r.Data.Name
}

func login(base, user string) (string, error) {
	st, body, err := call(base, "", "POST", "/auth/login", map[string]any{"username": user, "password": devdata.DevPassword})
	if err != nil || st != 200 {
		return "", fmt.Errorf("%s 登录失败：%d %s %v", user, st, body, err)
	}
	var r struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	err = json.Unmarshal(body, &r)
	return r.Data.Token, err
}

func call(base, token, method, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}
