package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"procurement/internal/app"
	"procurement/internal/config"
	"procurement/internal/devdata"
)

// fakeDeepSeek 假的大模型：第一轮查三样，第二轮对每笔可疑成交都交"异常"。status 不是 200 时直接报错。
func fakeDeepSeek(t *testing.T, status int, calls *atomic.Int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		var req struct {
			Model    string                           `json:"model"`
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "deepseek-flash" || r.Header.Get("X-Gateway-User") != "lisi" {
			t.Errorf("应该固定用 deepseek-flash，并带上点扫描的人：%s %s", req.Model, r.Header.Get("X-Gateway-User"))
		}
		var in struct {
			Suspects []struct {
				ID         uint64 `json:"id"`
				SupplierID uint64 `json:"supplier_id"`
				BuyerID    uint64 `json:"buyer_id"`
			} `json:"suspects"`
		}
		if err := json.Unmarshal([]byte(req.Messages[1].Content), &in); err != nil || len(in.Suspects) == 0 {
			t.Errorf("给模型的输入不对：%s", req.Messages[1].Content)
		}
		type call struct {
			name string
			args any
		}
		s := in.Suspects[0]
		todo := []call{{"get_deals", map[string]any{}}, {"get_supplier", map[string]any{"supplier_id": s.SupplierID}},
			{"get_buyer_record", map[string]any{"buyer_id": s.BuyerID}}, {"get_order", map[string]any{"deal_id": s.ID}}, {"get_quotes", map[string]any{}}}
		if len(req.Messages) > 2 {
			for _, m := range req.Messages {
				if m.Role == "tool" && strings.HasPrefix(m.Content, `{"error"`) {
					t.Errorf("工具报错：%s", m.Content)
				}
			}
			var results []any
			for _, x := range in.Suspects {
				results = append(results, map[string]any{"id": x.ID, "verdict": "abnormal", "level": "high", "reason": "测试结论",
					"evidence": []any{map[string]any{"source": "get_supplier", "text": "编出来的价格 987654 元"}}})
			}
			todo = []call{{"submit_conclusion", map[string]any{"results": results}}}
		}
		var tcs []any
		for _, c := range todo {
			args, _ := json.Marshal(c.args)
			tcs = append(tcs, map[string]any{"id": c.name, "type": "function", "function": map[string]any{"name": c.name, "arguments": string(args)}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "", "tool_calls": tcs}}},
			"usage":   map[string]any{"prompt_tokens": 100, "completion_tokens": 10},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

type scanView struct {
	ID    uint64 `json:"id"`
	Items []struct {
		Verdict        int      `json:"verdict"`
		SupplierName   string   `json:"supplier_name"`
		BuyerName      string   `json:"buyer_name"`
		IntroducedBy   string   `json:"introduced_by"`
		SelfIntroduced bool     `json:"self_introduced"`
		Steps          []string `json:"steps"`
		Evidence       []struct {
			Source   string `json:"source"`
			Verified bool   `json:"verified"`
		} `json:"evidence"`
	} `json:"items"`
}

func TestPriceScan(t *testing.T) {
	e := setup(t)
	if err := devdata.SeedPriceScan(context.Background(), e.gdb); err != nil {
		t.Fatal(err)
	}
	// 同一套路由，大模型换成假的
	use := func(status int) *atomic.Int32 {
		cfg, err := config.Load("../../config.yaml")
		if err != nil {
			t.Fatal(err)
		}
		cfg.MySQL.SQLLog = false
		cfg.Server.Mode = "test"
		var calls atomic.Int32
		cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Gateway = fakeDeepSeek(t, status, &calls).URL, "test", true
		srv := httptest.NewServer(app.New(cfg, e.gdb))
		t.Cleanup(srv.Close)
		e.base = srv.URL + "/api/v1"
		return &calls
	}
	calls := use(200)

	// 只有审批人、管理员能扫、能看
	for _, who := range []string{"zhangsan", "chenqi", "caiwu", "huaxin"} {
		e.expect(t, who, "POST", "/price-scans", nil, 403)
		e.expect(t, who, "GET", "/price-scans/latest", nil, 403)
	}
	if calls.Load() != 0 {
		t.Fatal("没权限的人不应该触发大模型")
	}

	body := string(e.expect(t, "lisi", "POST", "/price-scans", nil, 200))
	if !strings.Contains(body, `"type":"start"`) || !strings.Contains(body, "查供应商档案 恒达科技") || !strings.Contains(body, `"type":"done"`) {
		t.Fatalf("进度事件不全：%.500s", body)
	}
	var v scanView
	data(t, e.expect(t, "admin", "GET", "/price-scans/latest", nil, 200), &v) // 审批人扫的，管理员也看得到
	self := 0
	for _, it := range v.Items {
		if it.Verdict != 1 || len(it.Steps) < 3 || len(it.Evidence) != 1 || it.Evidence[0].Source != "供应商档案" {
			t.Fatalf("结果不完整：%+v", it)
		}
		if it.Evidence[0].Verified {
			t.Fatal("依据里编的数字应该被认出来")
		}
		if it.SelfIntroduced != (it.BuyerName == it.IntroducedBy) {
			t.Fatalf("引入人标记不对：%+v", it)
		}
		if it.SupplierName == "恒达科技" && it.SelfIntroduced && it.BuyerName == "吴十" {
			self++
		}
	}
	if self != 3 {
		t.Fatalf("恒达科技应该有 3 笔可疑（都是吴十引入、吴十下单），得到 %d", self)
	}

	// 密钥不对：告诉用户，不存半截结果
	use(401)
	if body := string(e.expect(t, "lisi", "POST", "/price-scans", nil, 200)); !strings.Contains(body, "密钥不对") {
		t.Fatalf("应该提示密钥不对：%s", body)
	}
	var after scanView
	data(t, e.expect(t, "lisi", "GET", "/price-scans/latest", nil, 200), &after)
	if after.ID != v.ID {
		t.Fatal("扫描失败不应该留下记录")
	}
}
