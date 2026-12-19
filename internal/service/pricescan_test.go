package service

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"procurement/internal/model"
	"procurement/internal/repository"
)

// mkDeals 造一个物料的成交：每个价格一笔，三家供应商轮着来，每隔 10 天一笔。
func mkDeals(material uint64, prices ...string) []repository.Deal {
	names := []string{"甲", "乙", "丙"}
	var out []repository.Deal
	for i, p := range prices {
		out = append(out, repository.Deal{ItemID: material*100 + uint64(i), MaterialID: material, MaterialName: "键盘", SupplierID: uint64(i%3 + 1),
			SupplierName: names[i%3], UnitPrice: decimal.RequireFromString(p), Quantity: 1,
			CreatedAt: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i*10)})
	}
	return out
}

func TestFindSuspects(t *testing.T) {
	cases := []struct {
		name   string
		prices []string
		want   []string // 应该挑出来的价格
	}{
		{"一家突然从 600 多涨到 800 多", []string{"630", "640", "625", "635", "845", "628"}, []string{"845"}},
		{"正常波动", []string{"630", "640", "625", "600", "660"}, nil},
		{"离谱的低价不影响别的单", []string{"360", "355", "36", "365", "350"}, []string{"36"}},
		{"成交太少，比不出来", []string{"100", "200", "300"}, nil},
	}
	for _, c := range cases {
		groups, n := findSuspects(mkDeals(1, c.prices...))
		if n != 1 {
			t.Errorf("%s：物料数 %d，应该是 1", c.name, n)
		}
		var got []string
		for _, g := range groups {
			for _, s := range g.suspects {
				got = append(got, s.deal.UnitPrice.String())
			}
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s：挑出 %v，应该是 %v", c.name, got, c.want)
		}
	}
}

// 参照价要去掉自己；同期参照只看其他供应商、前后 30 天。
func TestSuspectNumbers(t *testing.T) {
	groups, _ := findSuspects(mkDeals(1, "600", "600", "600", "600", "900"))
	s := groups[0].suspects[0]
	if s.baseline.String() != "600" || s.deviation.String() != "50" || s.peer == nil || s.peer.String() != "600" {
		t.Fatalf("参照价 %s、偏离 %s、同期 %v，应该是 600、50、600", s.baseline, s.deviation, s.peer)
	}
	// 偏离最大的物料排在前面：一次扫不完时先扫它
	groups, _ = findSuspects(append(mkDeals(1, "100", "100", "100", "100", "130"), mkDeals(2, "100", "100", "100", "100", "900")...))
	if len(groups) != 2 || groups[0].deals[0].MaterialID != 2 {
		t.Fatal("偏离最大的物料应该排在最前")
	}
}

func TestNumbersIn(t *testing.T) {
	seen := `{"price":"845.30","date":"2026-12-01","amount":"12000"}`
	for text, want := range map[string]bool{
		"12月1日成交 845.3 元":   true, // 尾巴上的 0 不算差别
		"合计 12,000 元，共 3 笔": true, // 千分位逗号去掉再比；3 太短不查
		"同期只要 612 元":        false,
		"只比 845.30 高出 1.6%": true, // 百分比是算出来的，不查
	} {
		if got := numbersIn(text, seen); got != want {
			t.Errorf("%q：得到 %v，应该是 %v", text, got, want)
		}
	}
}

// 结论交上来要过几道检查：没查够、漏了一笔、依据的来源没查过，都退回去。
func TestCheckConclusion(t *testing.T) {
	groups, _ := findSuspects(mkDeals(1, "600", "600", "600", "600", "900"))
	good := `{"results":[{"id":104,"verdict":"abnormal","level":"high","reason":"只有乙涨价","evidence":[{"source":"get_deals","text":"乙成交 900 元，其他 600 元"}]}]}`
	v := &investigation{group: groups[0], called: map[string]bool{"get_deals": true, "get_supplier": true}}
	if _, err := v.check(good); err == nil || !strings.Contains(err.Error(), "get_buyer_record") {
		t.Fatalf("没查采购员就交结论应该退回，得到 %v", err)
	}
	v.called["get_buyer_record"] = true
	for name, bad := range map[string]string{
		"漏了一笔":     `{"results":[]}`,
		"没有依据":     `{"results":[{"id":104,"verdict":"normal","reason":"行情","evidence":[]}]}`,
		"来源没查过":    strings.Replace(good, "get_deals", "get_quotes", 1),
		"结论不是规定的词": strings.Replace(good, "abnormal", "maybe", 1),
	} {
		if _, err := v.check(bad); err == nil {
			t.Errorf("%s：应该退回", name)
		}
	}
	m, err := v.check(good)
	if err != nil {
		t.Fatal(err)
	}
	v.seen.WriteString(`900 600`)
	a := v.results(m)[0]
	if a.Verdict != model.VerdictAbnormal || a.Level != 3 || a.Evidence[0].Source != "历史成交" || !a.Evidence[0].Verified || a.BaselinePrice.String() != "600" {
		t.Fatalf("结果不对：%+v", a)
	}
}
