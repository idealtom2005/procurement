package app_test // 外部测试包：和别的包一样只能用 app 导出的东西，测的是"从外面看"的行为

// 接口测试：用 httptest 起一个真实的 HTTP 服务（app.New，和 cmd/server 同一套路由、中间件、service、MySQL），
// 像前端一样发请求，检查状态码和业务码。要先起 compose 里的 MySQL（127.0.0.1:3307），连不上就跳过。
//
//	go test ./internal/app/ -v
//	go test -race ./internal/app/ -run Concurrent -v

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/devdata"
	"procurement/internal/logger"
)

// testEnv 是一次测试用的服务：地址、各人的 token、数据库（用来直接查 version 核对）。
type testEnv struct {
	base     string
	tokens   map[string]string
	gdb      *gorm.DB
	material uint64 // 显示器 1500 元
}

// setup 起服务并登录所有人。t.Helper() 让报错指到调用它的那一行，而不是这里。
func setup(t *testing.T) *testEnv {
	t.Helper()
	cfg, err := config.Load("../../config.yaml") // go test 在包目录下运行，配置在项目根目录
	if err != nil {
		t.Fatal(err)
	}
	cfg.MySQL.SQLLog = false
	cfg.Server.Mode = gin.TestMode
	log, _ := logger.New("error", "text")
	slog.SetDefault(log)

	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		t.Skipf("连不上 MySQL，跳过接口测试（先 docker compose up -d）：%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := devdata.SeedUsers(ctx, gdb, devdata.DevPassword); err != nil {
		t.Fatal(err)
	}
	if err := devdata.SeedMasterData(ctx, gdb); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(app.New(cfg, gdb))
	t.Cleanup(srv.Close) // 测试结束（不管成功失败）自动关掉
	e := &testEnv{base: srv.URL + "/api/v1", tokens: map[string]string{}, gdb: gdb}
	gdb.Raw("SELECT id FROM material WHERE code = 'M001'").Scan(&e.material)
	// 6-1：测试按"华信报显示器 1450、键盘 200 是最低价"来写；供应商在页面上改过价也拉回来
	for code, p := range map[string]string{"S001": "1450", "S003": "1480", "S004": "1520"} {
		gdb.Exec(`UPDATE supplier_quote q JOIN supplier s ON s.id = q.supplier_id JOIN material m ON m.id = q.material_id
			SET q.price = ?, q.status = 1 WHERE s.code = ? AND m.code = 'M001'`, p, code)
	}
	for code, p := range map[string]string{"S001": "200", "S003": "190", "S004": "210"} {
		gdb.Exec(`UPDATE supplier_quote q JOIN supplier s ON s.id = q.supplier_id JOIN material m ON m.id = q.material_id
			SET q.price = ?, q.status = 1 WHERE s.code = ? AND m.code = 'M002'`, p, code)
	}

	for _, u := range []string{"zhangsan", "lisi", "zhouba", "wangwu", "chenqi", "admin", "zhengshi", "caiwu", "huaxin", "lianchuang"} {
		st, code, body := e.do(u, "POST", "/auth/login", map[string]any{"username": u, "password": devdata.DevPassword})
		var r struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		if st != 200 || code != 0 || json.Unmarshal(body, &r) != nil {
			t.Fatalf("%s 登录失败：%d %s", u, st, body)
		}
		e.tokens[u] = r.Data.Token
	}
	return e
}

// submittedPR 张三建一张 3 万元的申请（审 1、2 两级）并提交，返回 id。提交后 version = 1。
func (e *testEnv) submittedPR(t *testing.T) uint64 {
	t.Helper()
	_, _, body := e.do("zhangsan", "POST", "/purchase-requests", map[string]any{
		"title": "接口测试", "items": []map[string]any{{"material_id": e.material, "quantity": 20}},
	})
	var r struct {
		Data struct {
			ID uint64 `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &r) != nil || r.Data.ID == 0 {
		t.Fatalf("建单失败：%s", body)
	}
	if st, _, body := e.do("zhangsan", "POST", fmt.Sprintf("/purchase-requests/%d/submit", r.Data.ID), nil); st != 200 {
		t.Fatalf("提交失败：%d %s", st, body)
	}
	return r.Data.ID
}

// do 发一个请求，返回 HTTP 状态码、业务码和原始响应体。who 为空就不带 token。
func (e *testEnv) do(who, method, path string, body any) (int, int, []byte) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+e.tokens[who])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, 0, []byte(err.Error())
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var r struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(b, &r)
	return resp.StatusCode, r.Code, b
}

// 一个用例 = 一张新提交的单 + 按顺序点的几下审批，每一下都核对状态码和业务码。
func TestApproveAPI(t *testing.T) {
	e := setup(t)
	type step struct {
		who        string
		wantStatus int
		wantCode   int
	}
	cases := []struct {
		name     string
		noSuchPR bool // true：审一张不存在的单
		steps    []step
	}{
		{"1 级审第 1 步", false, []step{{"lisi", 200, 0}}},
		{"两级依次审完", false, []step{{"lisi", 200, 0}, {"wangwu", 200, 0}}},
		{"2 级抢先审第 1 步", false, []step{{"wangwu", 403, 40303}}},
		{"周八晚一步再审第 1 步", false, []step{{"lisi", 200, 0}, {"zhouba", 403, 40303}}},
		{"批完再审", false, []step{{"lisi", 200, 0}, {"wangwu", 200, 0}, {"wangwu", 409, 40900}}},
		{"申请人没有审批权限", false, []step{{"zhangsan", 403, 40300}}},
		{"没带 token", false, []step{{"", 401, 40100}}},
		{"单据不存在", true, []step{{"lisi", 404, 40400}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var id uint64 = 999999999
			if !c.noSuchPR {
				id = e.submittedPR(t)
			}
			for i, s := range c.steps {
				st, code, body := e.do(s.who, "POST", fmt.Sprintf("/purchase-requests/%d/approve", id), map[string]any{"comment": "同意"})
				if st != s.wantStatus || code != s.wantCode {
					t.Fatalf("第 %d 下（%s）：得到 %d/%d，应该是 %d/%d；响应 %s", i+1, s.who, st, code, s.wantStatus, s.wantCode, body)
				}
			}
		})
	}
}

// 4-3 的 concdemo 改成测试：李四和周八同时审同一张单，必须正好一个 200、一个 409（40901），version 只加 1。
func TestConcurrentApprove(t *testing.T) {
	e := setup(t)
	for round := 1; round <= 10; round++ {
		id := e.submittedPR(t)

		start := make(chan struct{})
		var wg sync.WaitGroup
		who := []string{"lisi", "zhouba"}
		status := make([]int, 2) // 每个 goroutine 只写自己那一格，不会同时写同一个位置
		codes := make([]int, 2)
		for i := range who {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				status[i], codes[i], _ = e.do(who[i], "POST", fmt.Sprintf("/purchase-requests/%d/approve", id), map[string]any{"comment": "同意"})
			}()
		}
		close(start) // 两个 goroutine 同时出发
		wg.Wait()

		ok, conflict := 0, 0
		for i := range who {
			switch {
			case status[i] == 200:
				ok++
			case status[i] == 409 && codes[i] == 40901:
				conflict++
			}
		}
		var version uint32
		e.gdb.Raw("SELECT version FROM purchase_request WHERE id = ?", id).Scan(&version)
		if ok != 1 || conflict != 1 || version != 2 {
			t.Fatalf("第 %d 轮：李四 %d/%d、周八 %d/%d、version %d；应该正好一个 200、一个 409/40901，version 2",
				round, status[0], codes[0], status[1], codes[1], version)
		}
	}
}

// TestListMine 4-5 的申请列表：申请人只看到自己的单、最新的在第一个、一页最多 100 条。
func TestListMine(t *testing.T) {
	e := setup(t)
	id := e.submittedPR(t) // 张三刚提交的单，应该排在"我的申请"第一个

	var zs uint64
	e.gdb.Raw("SELECT id FROM user WHERE username = 'zhangsan'").Scan(&zs)

	type listResp struct {
		Data struct {
			List []struct {
				ID          uint64 `json:"id"`
				RequesterID uint64 `json:"requester_id"`
			} `json:"list"`
			Total int64 `json:"total"`
			Size  int   `json:"size"`
		} `json:"data"`
	}
	list := func(who, query string) listResp {
		t.Helper()
		st, code, body := e.do(who, "GET", "/purchase-requests"+query, nil)
		var r listResp
		if st != 200 || code != 0 || json.Unmarshal(body, &r) != nil {
			t.Fatalf("%s 查列表失败：%d %s", who, st, body)
		}
		return r
	}

	r := list("zhangsan", "?page=1&size=5")
	if len(r.Data.List) == 0 || len(r.Data.List) > 5 {
		t.Fatalf("一页应该 1~5 条，得到 %d 条", len(r.Data.List))
	}
	if r.Data.List[0].ID != id {
		t.Errorf("最新的单应该排第一个：想要 %d，得到 %d", id, r.Data.List[0].ID)
	}
	for _, x := range r.Data.List {
		if x.RequesterID != zs {
			t.Errorf("张三的列表里出现了别人的单 %d（申请人 %d）", x.ID, x.RequesterID)
		}
	}

	if got := list("zhangsan", "?size=100000").Data.Size; got != 20 {
		t.Errorf("size 超过 100 应该改回 20，得到 %d", got)
	}

	// 王五（2 级）：这张单还停在第 1 步，没轮到过他，列表里不该有
	for _, x := range list("wangwu", "?size=100").Data.List {
		if x.ID == id {
			t.Errorf("王五不该看到还没轮到他的单 %d", id)
		}
	}
}
