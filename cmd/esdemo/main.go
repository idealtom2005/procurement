// esdemo 是 4-9 的对比实验。
//
// 一、搜得到吗、多快：在 10 万条物料里搜几个申请人常打的词，看搜到几条、前 3 条是什么、每次多少毫秒。
//
//	go run ./cmd/esdemo -mode like   // 改前：MySQL LIKE '%关键字%'
//	go run ./cmd/esdemo -mode es     // 改后：Elasticsearch + IK 分词
//
// 二、改了物料，ES 跟得上吗（-sync）：陈七改一条物料的名字，张三多久能用新名字搜到。
//
//	go run ./cmd/esdemo -sync
//	  A 没有同步程序：只改了 MySQL，ES 里一直是旧的
//	  B 有同步程序（本地消息表 → Kafka → 消费者组 es-sync → ES）：多久能搜到
//	  C ES 停了再改：改物料成不成功、搜索还能不能用、ES 起来后多久补上（会 docker stop/start ES）
//
// 先跑 go run ./cmd/bulkmaterial 造 10 万条物料、go run ./cmd/esindex 导进 ES。
// 用的是和 cmd/server 同一套路由（app.New）。-sync 会改第一条造的"27 寸显示器"的名字，结束时改回来。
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
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/segmentio/kafka-go"
	"gorm.io/gorm"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
	"procurement/internal/model"
	"procurement/internal/mq"
	"procurement/internal/repository"
	"procurement/internal/search"
	"procurement/internal/service"
)

// 申请人真实会打的几种词：
var queries = []struct{ q, why string }{
	{"显示器", "和名称里的字一模一样"},
	{"显示屏", "同义词：库里叫显示器"},
	{"27寸显示器", "少了一个空格（库里是 27 寸显示器）"},
	{"显示器 27寸", "词序反了"},
	{"戴尔 27 寸显示器 4K", "名称 + 规格一起搜"},
}

const (
	rounds    = 20 // 每个词搜 20 次取平均
	esName    = "t5-elasticsearch-1"
	syncLimit = 3 * time.Minute // 等同步最多等这么久
)

func main() {
	if err := run(); err != nil {
		fmt.Println("✗", err)
		os.Exit(1)
	}
}

func run() error {
	mode := flag.String("mode", "es", "like = MySQL LIKE；es = Elasticsearch")
	syncDemo := flag.Bool("sync", false, "跑改物料后的同步实验")
	flag.Parse()
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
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
	srv := httptest.NewServer(app.New(cfg, gdb, app.WithSearchMode(*mode)))
	defer srv.Close()
	base := srv.URL + "/api/v1"

	zhangsan, err := login(base, "zhangsan")
	if err != nil {
		return err
	}
	if *syncDemo {
		chenqi, err := login(base, "chenqi")
		if err != nil {
			return err
		}
		return runSync(cfg, gdb, base, zhangsan, chenqi)
	}

	fmt.Printf("模式 %s，每个词搜 %d 次取平均\n\n", *mode, rounds)
	for _, x := range queries {
		var res searchResp
		start := time.Now()
		for range rounds {
			if res, err = searchAPI(base, zhangsan, x.q); err != nil {
				return err
			}
		}
		avg := time.Since(start) / rounds
		fmt.Printf("「%s」（%s）\n  搜到 %d 条，平均 %.1fms\n", x.q, x.why, res.Data.Total, float64(avg.Microseconds())/1000)
		for i, m := range res.Data.List {
			if i == 3 {
				break
			}
			fmt.Printf("  %d. %s / %s\n", i+1, m.Name, m.Spec)
		}
		fmt.Println()
	}
	return nil
}

// ---------- 二、同步实验 ----------

func runSync(cfg *config.Config, gdb *gorm.DB, base, zhangsan, chenqi string) error {
	ctx := context.Background()
	var m model.Material
	err := gdb.Where("code LIKE 'MBULK%' AND name LIKE '% 27 寸显示器'").Order("id").First(&m).Error
	if err != nil {
		return fmt.Errorf("没找到造的 27 寸显示器，先跑 go run ./cmd/bulkmaterial: %w", err)
	}
	orig := m.Name
	if err := mq.EnsureTopic(cfg.Kafka.Brokers[0], mq.TopicMaterialChanged, 3); err != nil {
		return err
	}
	rename := func(name string) (int, time.Duration, error) {
		start := time.Now()
		body := map[string]any{"name": name, "spec": m.Spec, "unit": m.Unit, "category": m.Category, "ref_price": m.RefPrice}
		st, b, err := call(base, chenqi, "PUT", fmt.Sprintf("/materials/%d", m.ID), body)
		if err == nil && st != 200 {
			err = fmt.Errorf("改名 %d %s", st, b)
		}
		return st, time.Since(start), err
	}
	// found：用 q 搜，结果里有这条物料、而且名字是 name
	found := func(q, name string) (bool, error) {
		r, err := searchAPI(base, zhangsan, q)
		if err != nil {
			return false, err
		}
		for _, x := range r.Data.List {
			if x.Name == name {
				return true, nil
			}
		}
		return false, nil
	}
	// waitFound 每 20ms 搜一次，直到搜到；返回从 since 起过了多久
	waitFound := func(q, name string, since time.Time) (time.Duration, error) {
		for time.Since(since) < syncLimit {
			ok, err := found(q, name)
			if err != nil {
				return 0, err
			}
			if ok {
				return time.Since(since), nil
			}
			time.Sleep(20 * time.Millisecond)
		}
		return 0, fmt.Errorf("%v 内没搜到「%s」", syncLimit, name)
	}

	fmt.Printf("物料 %s（id %d）原名「%s」\n\n", m.Code, m.ID, orig)

	// A：没有同步程序
	nameA := strings.Replace(orig, "寸", "寸电竞", 1)
	fmt.Println("A 没有同步程序：陈七改名，只改了 MySQL")
	if _, d, err := rename(nameA); err != nil {
		return err
	} else {
		fmt.Printf("  改名「%s」：200，%v\n", nameA, d.Round(time.Millisecond))
	}
	time.Sleep(3 * time.Second)
	okNew, _ := found("电竞显示器", nameA)
	okOld, _ := found(orig+" "+m.Spec, orig)
	fmt.Printf("  3 秒后搜「电竞显示器」能搜到新名字：%v\n", mark(okNew))
	fmt.Printf("  3 秒后搜原名，结果里还是旧名字：%v（ES 里是旧的副本）\n\n", mark(okOld))

	// B、C：起投递程序和 es-sync 消费者（和 cmd/server 里起的一样）
	bg := startSync(ctx, cfg, gdb)
	defer bg.stop()

	fmt.Println("B 有同步程序：本地消息表 → Kafka → es-sync → ES")
	// A 留下的那条消息会先被同步掉；等它同步完再开始计时
	if _, err := waitFound("电竞显示器", nameA, time.Now()); err != nil {
		return err
	}
	nameB := strings.Replace(orig, "寸", "寸曲面", 1)
	if _, d, err := rename(nameB); err != nil {
		return err
	} else {
		fmt.Printf("  改名「%s」：200，%v\n", nameB, d.Round(time.Millisecond))
	}
	t0 := time.Now()
	d, err := waitFound("曲面显示器", nameB, t0)
	if err != nil {
		return err
	}
	fmt.Printf("  改名后 %v 张三能用「曲面显示器」搜到新名字\n\n", d.Round(time.Millisecond))

	fmt.Println("C ES 停了再改")
	if err := docker("stop", esName); err != nil {
		return err
	}
	nameC := strings.Replace(orig, "寸", "寸护眼", 1)
	if _, d, err := rename(nameC); err != nil {
		return err
	} else {
		fmt.Printf("  ES 停着，改名「%s」：200，%v（只写 MySQL 和本地消息表，不碰 ES）\n", nameC, d.Round(time.Millisecond))
	}
	start := time.Now()
	r, err := searchAPI(base, zhangsan, "护眼显示器")
	if err != nil {
		return err
	}
	fmt.Printf("  ES 停着，搜「护眼显示器」：200，%d 条，%v（ES 连不上，退回 MySQL LIKE）\n",
		r.Data.Total, time.Since(start).Round(time.Millisecond))
	time.Sleep(3 * time.Second)
	fmt.Printf("  3 秒里同步失败了 %d 次（消费者原地重试，offset 不提交）\n", bg.fails())
	if err := docker("start", esName); err != nil {
		return err
	}
	t0 = time.Now()
	if err := waitES(cfg.ES.Addr); err != nil {
		return err
	}
	up := time.Since(t0)
	// ES 起来以后，用"搜到了、而且不是 LIKE 退回来的"判断补上了：直接查 ES
	es := search.New(cfg.ES.Addr, cfg.ES.Index)
	for time.Since(t0) < syncLimit {
		list, _, err := es.Search(ctx, "护眼显示器", 1, 20)
		if err == nil && contains(list, nameC) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	fmt.Printf("  docker start 后 %v ES 能用，%v ES 里是新名字\n\n", up.Round(time.Millisecond), time.Since(t0).Round(time.Millisecond))

	// 改回原名
	if _, _, err := rename(orig); err != nil {
		return err
	}
	if _, err := waitFound(orig+" "+m.Spec, orig, time.Now()); err != nil {
		return err
	}
	fmt.Printf("已改回原名「%s」，ES 也同步了\n", orig)
	return nil
}

// syncBG 实验里自己起的投递程序和 es-sync 消费者，数一下同步失败了几次。
type syncBG struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	failN  int
}

func startSync(ctx context.Context, cfg *config.Config, gdb *gorm.DB) *syncBG {
	b := &syncBG{}
	ctx, b.cancel = context.WithCancel(ctx)
	matSvc := service.NewMaterialService(gdb, repository.NewMaterialRepository(gdb), search.New(cfg.ES.Addr, cfg.ES.Index))
	h := mq.MaterialChangedHandler(matSvc.SyncToES)
	consumer := mq.NewConsumer(cfg.Kafka.Brokers, cfg.ES.Group, mq.TopicMaterialChanged,
		func(ctx context.Context, m kafka.Message) error {
			err := h(ctx, m)
			if err != nil {
				b.mu.Lock()
				b.failN++
				b.mu.Unlock()
			}
			return err
		})
	relay := mq.NewRelay(gdb, mq.NewWriter(cfg.Kafka.Brokers))
	b.wg.Add(2)
	go func() { defer b.wg.Done(); relay.Run(ctx) }()
	go func() { defer b.wg.Done(); _ = consumer.Run(ctx); consumer.Close() }()
	return b
}

func (b *syncBG) fails() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failN
}

func (b *syncBG) stop() {
	b.cancel()
	b.wg.Wait()
}

// waitES 等 ES 能用（集群健康接口返回 200）。
func waitES(addr string) error {
	for start := time.Now(); time.Since(start) < syncLimit; time.Sleep(200 * time.Millisecond) {
		resp, err := http.Get(addr + "/_cluster/health?wait_for_status=yellow&timeout=1s")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
	}
	return fmt.Errorf("ES %v 内没起来", syncLimit)
}

func contains(list []model.Material, name string) bool {
	for _, m := range list {
		if m.Name == name {
			return true
		}
	}
	return false
}

func mark(ok bool) string {
	if ok {
		return "✓"
	}
	return "✗"
}

func docker(args ...string) error {
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker %v：%v %s", args, err, out)
	}
	return nil
}

// ---------- HTTP ----------

type searchResp struct {
	Code int `json:"code"`
	Data struct {
		Total int64 `json:"total"`
		List  []struct {
			Name string `json:"name"`
			Spec string `json:"spec"`
		} `json:"list"`
	} `json:"data"`
}

func searchAPI(base, token, q string) (searchResp, error) {
	var r searchResp
	st, b, err := call(base, token, "GET", "/materials?size=20&q="+url.QueryEscape(q), nil)
	if err != nil {
		return r, err
	}
	if st != 200 {
		return r, fmt.Errorf("搜 %s：%d %s", q, st, b)
	}
	return r, json.Unmarshal(b, &r)
}

func login(base, user string) (string, error) {
	st, b, err := call(base, "", "POST", "/auth/login", map[string]any{"username": user, "password": devdata.DevPassword})
	if err != nil || st != 200 {
		return "", fmt.Errorf("%s 登录失败（先跑 go run ./cmd/seed）：%d %s %v", user, st, b, err)
	}
	var r struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	err = json.Unmarshal(b, &r)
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
