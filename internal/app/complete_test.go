package app_test

// 6-1 补全的接口：用户管理、供应商准入、物料、修改和撤回申请、订单列表、发票详情和重新匹配、历史成交价、管理员看板。

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// data 取响应里的 data 解析进 v。
func data(t *testing.T, body []byte, v any) {
	t.Helper()
	var r struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("解析响应失败：%s", body)
	}
	if err := json.Unmarshal(r.Data, v); err != nil {
		t.Fatalf("解析 data 失败：%s", body)
	}
}

// expect 发请求并核对状态码，返回响应体。
func (e *testEnv) expect(t *testing.T, who, method, path string, body any, want int) []byte {
	t.Helper()
	st, _, b := e.do(who, method, path, body)
	if st != want {
		t.Fatalf("%s %s %s：得到 %d，应该是 %d；响应 %s", who, method, path, st, want, b)
	}
	return b
}

// newPR 张三建一张 qty 台显示器的申请，返回 id（还是草稿）。
func (e *testEnv) newPR(t *testing.T, qty int) uint64 {
	t.Helper()
	b := e.expect(t, "zhangsan", "POST", "/purchase-requests", map[string]any{
		"title": "6-1 测试", "items": []map[string]any{{"material_id": e.material, "quantity": qty}},
	}, 200)
	var pr struct{ ID uint64 }
	data(t, b, &pr)
	return pr.ID
}

type prView struct {
	Status      int    `json:"status"`
	CurrentStep int8   `json:"current_step"`
	TotalAmount string `json:"total_amount"`
	Approvals   []struct {
		StepNo int8 `json:"step_no"`
		Status int  `json:"status"`
	} `json:"approvals"`
}

func (e *testEnv) getPR(t *testing.T, id uint64) prView {
	t.Helper()
	var v prView
	data(t, e.expect(t, "zhangsan", "GET", fmt.Sprintf("/purchase-requests/%d", id), nil, 200), &v)
	return v
}

// numbered 给测试数据起不重复的名字：测试物料17、测试供应商31……接口测试会在库里留下数据，重名的多了页面上分不清。
func (e *testEnv) numbered(table, prefix string) string {
	var n int
	e.gdb.Table(table).Where("name LIKE ?", prefix+"%").Select("COALESCE(MAX(CAST(SUBSTRING(name, ?) AS UNSIGNED)), 0)", len([]rune(prefix))+1).Scan(&n)
	return fmt.Sprintf("%s%d", prefix, n+1)
}

func (e *testEnv) markSent(t *testing.T, topic string, id uint64) {
	t.Cleanup(func() {
		e.gdb.Exec("UPDATE outbox_event SET status = 1 WHERE topic = ? AND msg_key = ?", topic, strconv.FormatUint(id, 10))
	})
}

func TestUserManage(t *testing.T) {
	e := setup(t)
	name := fmt.Sprintf("u%d", time.Now().UnixNano()%1e9)

	e.expect(t, "zhangsan", "GET", "/users", nil, 403) // 只有管理员能管用户
	var page struct{ Total int64 }
	data(t, e.expect(t, "admin", "GET", "/users?q=zhang", nil, 200), &page)
	if page.Total < 1 {
		t.Fatal("按 zhang 应该找到张三")
	}

	e.expect(t, "admin", "POST", "/users", map[string]any{"username": name, "password": "pass12345", "real_name": "测试", "role": "approver"}, 400) // 审批人要有级别
	b := e.expect(t, "admin", "POST", "/users", map[string]any{"username": name, "password": "pass12345", "real_name": "测试", "role": "approver", "approval_level": 2}, 200)
	if strings.Contains(string(b), "password") {
		t.Fatal("响应里不能有密码哈希")
	}
	var u struct{ ID uint64 }
	data(t, b, &u)
	e.expect(t, "admin", "POST", "/users", map[string]any{"username": name, "password": "pass12345", "real_name": "测试", "role": "buyer"}, 409) // 用户名重复

	// 新用户能登录；停用后不能登录
	e.expect(t, "", "POST", "/auth/login", map[string]any{"username": name, "password": "pass12345"}, 200)
	e.expect(t, "admin", "PATCH", fmt.Sprintf("/users/%d", u.ID), map[string]any{"role": "buyer", "status": 2}, 200)
	var level int8
	e.gdb.Raw("SELECT approval_level FROM user WHERE id = ?", u.ID).Scan(&level)
	if level != 0 {
		t.Fatalf("改成采购员后审批级别应该清零，实际 %d", level)
	}
	e.expect(t, "", "POST", "/auth/login", map[string]any{"username": name, "password": "pass12345"}, 403)

	var adminID uint64
	e.gdb.Raw("SELECT id FROM user WHERE username = 'admin'").Scan(&adminID)
	e.expect(t, "admin", "PATCH", fmt.Sprintf("/users/%d", adminID), map[string]any{"status": 2}, 403) // 不能改自己
}

func TestSupplierReview(t *testing.T) {
	e := setup(t)
	code := fmt.Sprintf("T%d", time.Now().UnixNano()%1e9)
	name := e.numbered("supplier", "测试供应商")

	e.expect(t, "zhangsan", "POST", "/suppliers", map[string]any{"code": code, "name": name}, 403)
	var sup struct {
		ID     uint64
		Status int8
	}
	data(t, e.expect(t, "chenqi", "POST", "/suppliers", map[string]any{"code": code, "name": name}, 200), &sup)
	if sup.Status != 1 {
		t.Fatalf("新引入的应该是待审核（1），实际 %d", sup.Status)
	}
	e.expect(t, "chenqi", "POST", "/suppliers", map[string]any{"code": code, "name": "重复"}, 409)
	path := fmt.Sprintf("/suppliers/%d", sup.ID)

	// 待审核的不能下单：列表里按状态 1 能找到它
	var list struct {
		List []struct{ ID uint64 }
	}
	data(t, e.expect(t, "admin", "GET", "/suppliers?status=1&size=100", nil, 200), &list)
	found := false
	for _, x := range list.List {
		found = found || x.ID == sup.ID
	}
	if !found {
		t.Fatal("待审核列表里应该有刚引入的供应商")
	}

	e.expect(t, "chenqi", "POST", path+"/approve", nil, 403)                        // 采购员不能审核
	e.expect(t, "admin", "POST", path+"/reject", map[string]any{}, 400)             // 驳回要写原因
	e.expect(t, "admin", "PATCH", path+"/status", map[string]any{"status": 4}, 409) // 待审核的不能直接停用
	e.expect(t, "admin", "POST", path+"/approve", map[string]any{"comment": "资质齐全"}, 200)
	e.expect(t, "admin", "POST", path+"/approve", nil, 409) // 审过了不能再审
	var st int8
	e.gdb.Raw("SELECT status FROM supplier WHERE id = ?", sup.ID).Scan(&st)
	if st != 2 {
		t.Fatalf("审核通过应该是启用（2），实际 %d", st)
	}
	// 列表里看得到引入人、审核人的名字（准入审核要看得出"谁引入、谁审"）
	var named struct {
		List []struct {
			ID             uint64
			CreatedByName  string `json:"created_by_name"`
			ReviewedByName string `json:"reviewed_by_name"`
		}
	}
	data(t, e.expect(t, "admin", "GET", "/suppliers?status=2&size=100", nil, 200), &named)
	seen := false
	for _, x := range named.List {
		if x.ID == sup.ID {
			seen = true
			if x.CreatedByName != "陈七" || x.ReviewedByName != "管理员" {
				t.Fatalf("引入人应该是陈七、审核人应该是管理员，实际 %+v", x)
			}
		}
	}
	if !seen {
		t.Fatal("启用列表里应该有刚审核通过的供应商")
	}
	e.expect(t, "admin", "PATCH", path+"/status", map[string]any{"status": 4}, 200)
	var got struct{ Status int8 }
	data(t, e.expect(t, "zhangsan", "GET", path, nil, 200), &got) // 详情走缓存：改完删了缓存，读到新状态
	if got.Status != 4 {
		t.Fatalf("停用后详情应该是 4，实际 %d", got.Status)
	}

	// 审核人不能是引入人：造一家管理员自己引入的（真实角色里管理员没有引入权限，这里直接写库）
	var adminID uint64
	e.gdb.Raw("SELECT id FROM user WHERE username = 'admin'").Scan(&adminID)
	code2 := code + "A"
	e.gdb.Exec("INSERT INTO supplier (code, name, status, created_by) VALUES (?, ?, 1, ?)", code2, e.numbered("supplier", "测试供应商"), adminID)
	var id2 uint64
	e.gdb.Raw("SELECT id FROM supplier WHERE code = ?", code2).Scan(&id2)
	if _, code, _ := e.do("admin", "POST", fmt.Sprintf("/suppliers/%d/approve", id2), nil); code != 40302 {
		t.Fatalf("审核自己引入的供应商应该 403/40302，实际 %d", code)
	}
}

func TestMaterialCRUD(t *testing.T) {
	e := setup(t)
	code := fmt.Sprintf("TM%d", time.Now().UnixNano()%1e9)
	name := e.numbered("material", "测试物料")
	body := map[string]any{"code": code, "name": name, "unit": "个", "ref_price": "12.5"}

	e.expect(t, "zhangsan", "POST", "/materials", body, 403)
	var m struct{ ID uint64 }
	data(t, e.expect(t, "chenqi", "POST", "/materials", body, 200), &m)
	e.markSent(t, "material.changed", m.ID)
	e.expect(t, "chenqi", "POST", "/materials", body, 409)

	var n int64
	e.gdb.Raw("SELECT COUNT(*) FROM outbox_event WHERE topic = 'material.changed' AND msg_key = ?", strconv.FormatUint(m.ID, 10)).Scan(&n)
	if n != 1 {
		t.Fatalf("新建物料应该在本地消息表留 1 条 material.changed，实际 %d", n)
	}
	var got struct {
		Name     string
		RefPrice string `json:"ref_price"`
	}
	data(t, e.expect(t, "zhangsan", "GET", fmt.Sprintf("/materials/%d", m.ID), nil, 200), &got)
	if got.Name != name || got.RefPrice != "12.5" {
		t.Fatalf("详情不对：%+v", got)
	}
	e.expect(t, "zhangsan", "GET", "/materials/999999999", nil, 404)

	// 新物料还没成交过：历史成交价是空列表 []，不能是 null（null 会让页面一直转圈）
	if b := e.expect(t, "zhangsan", "GET", fmt.Sprintf("/materials/%d/price-history", m.ID), nil, 200); !strings.Contains(string(b), `"list":[]`) {
		t.Fatalf("没有成交记录时 list 应该是 []，实际 %s", b)
	}
	// 没有供应商报价的物料不能申请（批下来也没人供货）
	if st, _, b := e.do("zhangsan", "POST", "/purchase-requests", map[string]any{
		"title": "x", "items": []map[string]any{{"material_id": m.ID, "quantity": 1}},
	}); st != 400 || !strings.Contains(string(b), "还没有供应商报价") {
		t.Fatalf("没报价的物料申请应该 400，实际 %d %s", st, b)
	}
	e.expect(t, "chenqi", "PATCH", fmt.Sprintf("/materials/%d/status", m.ID), map[string]any{"status": 2}, 200)
	// 停用的物料不能再建申请
	e.expect(t, "zhangsan", "POST", "/purchase-requests", map[string]any{
		"title": "x", "items": []map[string]any{{"material_id": m.ID, "quantity": 1}},
	}, 400)

	var page struct{ Total int64 }
	data(t, e.expect(t, "chenqi", "GET", "/materials?size=5", nil, 200), &page) // 不带 q：全部列表
	if page.Total < 2 {
		t.Fatalf("物料列表总数不对：%d", page.Total)
	}
}

func TestUpdateAndCancelPR(t *testing.T) {
	e := setup(t)

	// 驳回 → 修改（回到草稿、金额变了）→ 再提交 → 新的审批步骤接着编号 → 审完
	id := e.submittedPR(t) // 20 台 3 万，审 1、2 两级
	path := fmt.Sprintf("/purchase-requests/%d", id)
	e.markSent(t, "pr.approved", id)
	edit := map[string]any{"title": "改成 5 台", "items": []map[string]any{{"material_id": e.material, "quantity": 5}}}
	e.expect(t, "zhangsan", "PUT", path, edit, 409) // 审批中不能改
	e.expect(t, "lisi", "POST", path+"/reject", map[string]any{"comment": "数量太多"}, 200)
	e.expect(t, "zhengshi", "PUT", path, edit, 404) // 别人的单当作不存在
	e.expect(t, "zhangsan", "PUT", path, edit, 200)
	if v := e.getPR(t, id); v.Status != 1 || v.TotalAmount != "7416.65" { // 5 × 三家均价 1483.33
		t.Fatalf("改完应该是草稿、总额 7416.65，实际 %+v", v)
	}
	e.expect(t, "zhangsan", "POST", path+"/submit", nil, 200)
	v := e.getPR(t, id)
	if v.CurrentStep != 3 || len(v.Approvals) != 3 {
		t.Fatalf("再提交后应该轮到第 3 步、一共 3 条记录（前两条是历史），实际 %+v", v)
	}
	e.expect(t, "lisi", "POST", path+"/approve", nil, 200) // 不到 1 万只审 1 级，第 3 步就是最后一步
	if v := e.getPR(t, id); v.Status != 3 {
		t.Fatalf("应该已批准，实际 %d", v.Status)
	}
	e.expect(t, "zhangsan", "POST", path+"/cancel", nil, 409) // 已批准的不能撤回

	// 审批中撤回：后面的步骤都关闭，李四的待办里没有它，再审 409
	id2 := e.submittedPR(t)
	path2 := fmt.Sprintf("/purchase-requests/%d", id2)
	e.expect(t, "zhengshi", "POST", path2+"/cancel", nil, 404)
	e.expect(t, "zhangsan", "POST", path2+"/cancel", nil, 200)
	v2 := e.getPR(t, id2)
	if v2.Status != 5 {
		t.Fatalf("应该已撤回（5），实际 %d", v2.Status)
	}
	for _, a := range v2.Approvals {
		if a.Status != 4 {
			t.Fatalf("撤回后每一步都应该已关闭（4），第 %d 步是 %d", a.StepNo, a.Status)
		}
	}
	var todo struct {
		List []struct{ ID uint64 }
	}
	data(t, e.expect(t, "lisi", "GET", "/approvals/todo", nil, 200), &todo)
	for _, x := range todo.List {
		if x.ID == id2 {
			t.Fatal("撤回的单不该还在李四的待办里")
		}
	}
	e.expect(t, "lisi", "POST", path2+"/approve", nil, 409)

	// 草稿也能撤回
	id3 := e.newPR(t, 1)
	e.expect(t, "zhangsan", "POST", fmt.Sprintf("/purchase-requests/%d/cancel", id3), nil, 200)
}

// approvedPR 张三建一张申请（显示器 20 台，可选再加键盘 20 个），李四、王五审完，返回 id。
func (e *testEnv) approvedPR(t *testing.T, keyboard bool) uint64 {
	t.Helper()
	items := []map[string]any{{"material_id": e.material, "quantity": 20}}
	if keyboard {
		items = append(items, map[string]any{"material_id": e.keyboard(), "quantity": 20})
	}
	var pr struct{ ID uint64 }
	data(t, e.expect(t, "zhangsan", "POST", "/purchase-requests", map[string]any{"title": "6-1 测试", "items": items}, 200), &pr)
	e.markSent(t, "pr.approved", pr.ID)
	path := fmt.Sprintf("/purchase-requests/%d", pr.ID)
	e.expect(t, "zhangsan", "POST", path+"/submit", nil, 200)
	for _, who := range []string{"lisi", "wangwu"} {
		e.expect(t, who, "POST", path+"/approve", nil, 200)
	}
	return pr.ID
}

func (e *testEnv) keyboard() uint64 {
	var id uint64
	e.gdb.Raw("SELECT id FROM material WHERE code = 'M002'").Scan(&id)
	return id
}

func (e *testEnv) supplier(code string) uint64 {
	var id uint64
	e.gdb.Raw("SELECT id FROM supplier WHERE code = ?", code).Scan(&id)
	return id
}

type orderResp struct {
	List []struct {
		ID         uint64
		SupplierID uint64 `json:"supplier_id"`
		Items      []struct {
			ID         uint64 `json:"id"`
			MaterialID uint64 `json:"material_id"`
			UnitPrice  string `json:"unit_price"`
		}
	}
}

// 6-1：报价、均价、按物料选供应商、拆单、没选最低价要写理由，以及谁能看到供应商信息。
func TestQuoteAndSplitOrder(t *testing.T) {
	e := setup(t)
	kb := e.keyboard()
	s1, s3, s4 := e.supplier("S001"), e.supplier("S003"), e.supplier("S004")

	// 均价：申请人只看到均价和家数，看不到各家报价；采购员看得到
	var q struct {
		AvgPrice   string `json:"avg_price"`
		QuoteCount int    `json:"quote_count"`
		Quotes     []any  `json:"quotes"`
		MinPrice   string `json:"min_price"`
	}
	data(t, e.expect(t, "zhangsan", "GET", fmt.Sprintf("/materials/%d/quotes", e.material), nil, 200), &q)
	if q.AvgPrice != "1483.33" || q.QuoteCount != 3 || q.Quotes != nil {
		t.Fatalf("申请人应该只看到均价 1483.33、3 家，实际 %+v", q)
	}
	data(t, e.expect(t, "chenqi", "GET", fmt.Sprintf("/materials/%d/quotes", e.material), nil, 200), &q)
	if len(q.Quotes) != 3 || q.MinPrice != "1450" || !strings.Contains(fmt.Sprint(q.Quotes[0]), "华信电子") {
		t.Fatalf("采购员应该看到 3 家报价（带供应商名字）、最低 1450，实际 %+v", q)
	}

	id := e.approvedPR(t, true) // 显示器 + 键盘
	order := func(who string, lines ...map[string]any) (int, []byte) {
		st, _, b := e.do(who, "POST", "/purchase-orders", map[string]any{"pr_id": id, "items": lines})
		return st, b
	}
	mon := func(sup uint64, reason string) map[string]any {
		return map[string]any{"material_id": e.material, "supplier_id": sup, "reason": reason}
	}
	kbd := func(sup uint64) map[string]any { return map[string]any{"material_id": kb, "supplier_id": sup} }

	if st, b := order("chenqi", mon(s1, "")); st != 400 {
		t.Fatalf("键盘没选供应商应该 400，实际 %d %s", st, b)
	}
	if st, b := order("chenqi", mon(s4, ""), kbd(s3)); st != 400 || !strings.Contains(string(b), "理由") {
		t.Fatalf("显示器选了京东（1520，不是最低）不写理由应该 400，实际 %d %s", st, b)
	}
	// 显示器选京东（写理由）、键盘选联创（最低 190）→ 拆成两张订单
	st, b := order("chenqi", mon(s4, "京东次日达，赶入职"), kbd(s3))
	if st != 200 {
		t.Fatalf("下单应该成功，实际 %d %s", st, b)
	}
	var r orderResp
	data(t, b, &r)
	if len(r.List) != 2 {
		t.Fatalf("应该按供应商拆成 2 张订单，实际 %d 张", len(r.List))
	}
	price := map[uint64]string{}
	for _, po := range r.List {
		for _, it := range po.Items {
			price[it.MaterialID] = fmt.Sprintf("%d:%s", po.SupplierID, it.UnitPrice)
		}
	}
	if price[e.material] != fmt.Sprintf("%d:1520", s4) || price[kb] != fmt.Sprintf("%d:190", s3) {
		t.Fatalf("成交价应该是所选供应商的报价，实际 %v", price)
	}
	var reason string
	e.gdb.Raw("SELECT price_reason FROM po_item WHERE po_id IN ? AND material_id = ?", []uint64{r.List[0].ID, r.List[1].ID}, e.material).Scan(&reason)
	if reason != "京东次日达，赶入职" {
		t.Fatalf("理由应该存下来，实际 %q", reason)
	}
	if st, _ := order("chenqi", mon(s1, ""), kbd(s3)); st != 409 {
		t.Fatalf("同一张申请再下一次应该 409，实际 %d", st)
	}

	// 申请详情：张三看到 2 张订单但看不到供应商名字，采购员看得到
	var pr struct {
		Orders []struct {
			SupplierName string `json:"supplier_name"`
		}
	}
	data(t, e.expect(t, "zhangsan", "GET", fmt.Sprintf("/purchase-requests/%d", id), nil, 200), &pr)
	if len(pr.Orders) != 2 || pr.Orders[0].SupplierName != "" {
		t.Fatalf("张三应该看到 2 张订单、没有供应商名字，实际 %+v", pr.Orders)
	}
	data(t, e.expect(t, "chenqi", "GET", fmt.Sprintf("/purchase-requests/%d", id), nil, 200), &pr)
	if pr.Orders[0].SupplierName == "" {
		t.Fatal("采购员应该看到供应商名字")
	}
	// 历史成交价：张三看不到成交给了谁
	if b := e.expect(t, "zhangsan", "GET", fmt.Sprintf("/materials/%d/price-history", e.material), nil, 200); strings.Contains(string(b), "supplier_name") {
		t.Fatalf("申请人看历史成交价不该有供应商名字：%s", b)
	}
}

func TestSupplierQuotes(t *testing.T) {
	e := setup(t)
	kb := e.keyboard()
	e.expect(t, "chenqi", "GET", "/supplier-quotes", nil, 403) // 只有供应商账号能管报价

	type myQuotes struct {
		List []struct {
			ID         uint64
			MaterialID uint64 `json:"material_id"`
			Price      string
		}
		Total int
	}
	find := func(who string) (uint64, string) { // 每家约 200 条报价，一页最多 100 条：翻完所有页
		for page := 1; ; page++ {
			var r myQuotes
			data(t, e.expect(t, who, "GET", fmt.Sprintf("/supplier-quotes?size=100&page=%d", page), nil, 200), &r)
			for _, x := range r.List {
				if x.MaterialID == kb {
					return x.ID, x.Price
				}
			}
			if page*100 >= r.Total {
				return 0, ""
			}
		}
	}
	e.expect(t, "huaxin", "POST", "/supplier-quotes", map[string]any{"material_id": kb, "price": "0"}, 400)
	e.expect(t, "huaxin", "POST", "/supplier-quotes", map[string]any{"material_id": kb, "price": "188.5"}, 200) // 改价
	t.Cleanup(func() {
		e.gdb.Exec("UPDATE supplier_quote SET price = 200, status = 1 WHERE supplier_id = ? AND material_id = ?", e.supplier("S001"), kb)
	})
	hx, p := find("huaxin")
	if p != "188.5" {
		t.Fatalf("华信的键盘报价应该改成 188.5，实际 %s", p)
	}
	lc, lp := find("lianchuang")
	if lp != "190" {
		t.Fatalf("联创只看到自己的报价 190，实际 %s", lp)
	}
	e.expect(t, "huaxin", "PATCH", fmt.Sprintf("/supplier-quotes/%d/status", lc), map[string]any{"status": 2}, 404) // 不能动别家的
	e.expect(t, "huaxin", "PATCH", fmt.Sprintf("/supplier-quotes/%d/status", hx), map[string]any{"status": 2}, 200)
	var q struct {
		QuoteCount int `json:"quote_count"`
	}
	data(t, e.expect(t, "zhangsan", "GET", fmt.Sprintf("/materials/%d/quotes", kb), nil, 200), &q)
	if q.QuoteCount != 2 {
		t.Fatalf("华信下架后键盘应该只剩 2 家报价，实际 %d", q.QuoteCount)
	}
}

// 全流程（6-1）：下单 → 华信发 12 台 → 张三按物料收 12 台（多收被拒）→ 华信开 20 台的票（有差异）
// → 财务重新匹配还是差异、不能放款 → 华信再发 8 台、张三收 8 台 → 财务重新匹配通过 → 放款。
func TestShipReceiveInvoicePay(t *testing.T) {
	e := setup(t)
	id := e.approvedPR(t, false)
	s1 := e.supplier("S001")
	var r orderResp
	data(t, e.expect(t, "chenqi", "POST", "/purchase-orders", map[string]any{"pr_id": id,
		"items": []map[string]any{{"material_id": e.material, "supplier_id": s1}}}, 200), &r)
	po := r.List[0]
	line := po.Items[0].ID
	poPath := fmt.Sprintf("/purchase-orders/%d", po.ID)
	prPath := fmt.Sprintf("/purchase-requests/%d", id)
	ship := func(who string, n int) int {
		st, _, _ := e.do(who, "POST", poPath+"/shipments", map[string]any{"items": []map[string]any{{"po_item_id": line, "quantity": n}}})
		return st
	}
	recv := func(n int) int {
		st, _, _ := e.do("zhangsan", "POST", prPath+"/receipts", map[string]any{"items": []map[string]any{{"material_id": e.material, "quantity": n}}})
		return st
	}

	// 数据权限：联创看不到、发不了华信的单；采购员不能发货
	e.expect(t, "lianchuang", "GET", poPath, nil, 404)
	if st := ship("lianchuang", 1); st != 404 {
		t.Fatalf("联创给华信的单发货应该 404，实际 %d", st)
	}
	if st := ship("chenqi", 1); st != 403 {
		t.Fatalf("采购员发货应该 403，实际 %d", st)
	}
	if st := recv(1); st != 409 {
		t.Fatalf("还没发货就收货应该 409，实际 %d", st)
	}
	if st := ship("huaxin", 12); st != 200 {
		t.Fatalf("华信发 12 台应该成功，实际 %d", st)
	}
	if st := ship("huaxin", 9); st != 409 {
		t.Fatalf("再发 9 台（12 + 9 > 20）应该 409，实际 %d", st)
	}
	if st := recv(13); st != 409 {
		t.Fatalf("收 13 台（只发了 12）应该 409，实际 %d", st)
	}
	if st := recv(12); st != 200 {
		t.Fatalf("收 12 台应该成功，实际 %d", st)
	}
	// 待我收货：这一行订 20、发 12、收 12（还有 8 台没发）；郑十的列表里没有它
	var todo struct {
		List []struct {
			PRID        uint64 `json:"pr_id"`
			Quantity    int
			ShippedQty  int `json:"shipped_qty"`
			ReceivedQty int `json:"received_qty"`
		}
	}
	data(t, e.expect(t, "zhangsan", "GET", "/receipts/todo?size=100", nil, 200), &todo)
	found := false
	for _, x := range todo.List {
		if x.PRID == id {
			found = x.Quantity == 20 && x.ShippedQty == 12 && x.ReceivedQty == 12
		}
	}
	if !found {
		t.Fatalf("张三的待收货里应该有这张申请：订 20、发 12、收 12，实际 %+v", todo.List)
	}
	data(t, e.expect(t, "zhengshi", "GET", "/receipts/todo", nil, 200), &todo)
	for _, x := range todo.List {
		if x.PRID == id {
			t.Fatal("郑十的待收货里不该有张三的申请")
		}
	}
	e.expect(t, "chenqi", "GET", "/receipts/todo", nil, 403)

	// 华信的待发货列表里有这张单
	var mine struct {
		List []struct{ ID uint64 }
	}
	data(t, e.expect(t, "huaxin", "GET", "/purchase-orders?todo=ship&size=100", nil, 200), &mine)
	found = false
	for _, x := range mine.List {
		found = found || x.ID == po.ID
	}
	if !found {
		t.Fatal("华信的待发货列表里应该有这张单")
	}
	// 收了 12 台、一张票没开，也在待开票里；todo 写错了返回 400
	data(t, e.expect(t, "huaxin", "GET", "/purchase-orders?todo=invoice&size=100", nil, 200), &mine)
	found = false
	for _, x := range mine.List {
		found = found || x.ID == po.ID
	}
	if !found {
		t.Fatal("华信的待开票列表里应该有这张单")
	}
	e.expect(t, "huaxin", "GET", "/purchase-orders?todo=xxx", nil, 400)

	// 开票：采购员不能再录发票；华信开 20 台（只收了 12）→ 有差异
	invNo := fmt.Sprintf("INV%d", time.Now().UnixNano()%1e9)
	invBody := map[string]any{"invoice_no": invNo, "po_id": po.ID, "invoice_date": "2026-12-16",
		"items": []map[string]any{{"po_item_id": line, "quantity": 20}}}
	e.expect(t, "chenqi", "POST", "/invoices", invBody, 403)
	var inv struct {
		ID          uint64
		MatchStatus int    `json:"match_status"`
		TotalAmount string `json:"total_amount"`
	}
	data(t, e.expect(t, "huaxin", "POST", "/invoices", invBody, 200), &inv)
	if inv.MatchStatus != 3 || inv.TotalAmount != "29000" {
		t.Fatalf("开 20 台、只收 12 台应该有差异，金额按订单价 1450 算 29000，实际 %+v", inv)
	}
	invPath := fmt.Sprintf("/invoices/%d", inv.ID)
	e.expect(t, "zhangsan", "GET", invPath, nil, 200)
	e.expect(t, "zhengshi", "GET", invPath, nil, 404)
	e.expect(t, "lianchuang", "GET", invPath, nil, 404)
	e.expect(t, "chenqi", "POST", invPath+"/rematch", nil, 403)
	e.expect(t, "caiwu", "POST", invPath+"/pay", nil, 409) // 没匹配通过不能放款
	data(t, e.expect(t, "caiwu", "POST", invPath+"/rematch", nil, 200), &inv)
	if inv.MatchStatus != 3 {
		t.Fatalf("还没补收货，重新匹配应该还是有差异，实际 %d", inv.MatchStatus)
	}

	if st := ship("huaxin", 8); st != 200 {
		t.Fatalf("华信再发 8 台应该成功，实际 %d", st)
	}
	// 待收货分页：现在就能收的（刚又发了 8 台）排在第一行；每页只给要的条数，总数不变
	var paged struct {
		List []struct {
			PRID uint64 `json:"pr_id"`
		}
		Total int
	}
	data(t, e.expect(t, "zhangsan", "GET", "/receipts/todo?page=1&size=1", nil, 200), &paged)
	if len(paged.List) != 1 || paged.List[0].PRID != id {
		t.Fatalf("能收的应该排在第一行，且一页只有 1 条：%+v", paged)
	}
	total := paged.Total
	data(t, e.expect(t, "zhangsan", "GET", fmt.Sprintf("/receipts/todo?page=%d&size=1", total+1), nil, 200), &paged)
	if len(paged.List) != 0 || paged.Total != total {
		t.Fatalf("超过最后一页应该是空列表、总数不变：%+v", paged)
	}

	if st := recv(8); st != 200 {
		t.Fatalf("张三再收 8 台应该成功，实际 %d", st)
	}
	data(t, e.expect(t, "caiwu", "POST", invPath+"/rematch", nil, 200), &inv)
	if inv.MatchStatus != 2 {
		t.Fatalf("补收货后重新匹配应该通过，实际 %d", inv.MatchStatus)
	}
	e.expect(t, "admin", "POST", invPath+"/pay", nil, 403) // 管理员不能放款（职责分离）
	e.expect(t, "caiwu", "POST", invPath+"/pay", nil, 200)
	e.expect(t, "caiwu", "POST", invPath+"/pay", nil, 409) // 不能放两次

	var detail struct {
		Status    int
		BuyerName string `json:"buyer_name"`
		Shipments []any
		Receipts  []any
		Invoices  []struct {
			PayStatus int `json:"pay_status"`
		}
	}
	data(t, e.expect(t, "caiwu", "GET", poPath, nil, 200), &detail)
	if detail.Status != 4 || len(detail.Shipments) != 2 || len(detail.Receipts) != 2 || len(detail.Invoices) != 1 ||
		detail.Invoices[0].PayStatus != 1 || detail.BuyerName != "陈七" {
		t.Fatalf("订单应该已完成、2 次发货、2 次收货、1 张已付款发票、采购员陈七，实际 %+v", detail)
	}

	// 华信的待收款里没有它了（已付款），已付款里有
	var invs struct {
		List []struct{ ID uint64 }
	}
	data(t, e.expect(t, "huaxin", "GET", "/invoices?pay_status=1&size=100", nil, 200), &invs)
	found = false
	for _, x := range invs.List {
		found = found || x.ID == inv.ID
	}
	if !found {
		t.Fatal("华信的已收款发票里应该有这张")
	}

	// 申请详情：按物料看下单、已发、已收
	var prd struct {
		Items []struct {
			OrderedQty  int `json:"ordered_qty"`
			ShippedQty  int `json:"shipped_qty"`
			ReceivedQty int `json:"received_qty"`
		}
	}
	data(t, e.expect(t, "zhangsan", "GET", prPath, nil, 200), &prd)
	if it := prd.Items[0]; it.OrderedQty != 20 || it.ShippedQty != 20 || it.ReceivedQty != 20 {
		t.Fatalf("显示器应该订 20、发 20、收 20，实际 %+v", it)
	}

	// 历史成交价里最新一条是 1450（采购员看得到供应商）
	var hist struct {
		List []struct {
			UnitPrice    string `json:"unit_price"`
			SupplierName string `json:"supplier_name"`
		}
	}
	data(t, e.expect(t, "chenqi", "GET", fmt.Sprintf("/materials/%d/price-history", e.material), nil, 200), &hist)
	if len(hist.List) == 0 || hist.List[0].UnitPrice != "1450" || hist.List[0].SupplierName != "华信电子" {
		t.Fatalf("最新一条成交价应该是华信 1450，实际 %+v", hist.List)
	}
}

func TestDashboard(t *testing.T) {
	e := setup(t)
	e.submittedPR(t) // 今天至少有一张，第 1 级至少积压一条

	e.expect(t, "chenqi", "GET", "/admin/dashboard", nil, 403)
	var d struct {
		PRCount int64 `json:"pr_count"`
		Daily   []struct {
			K string
			N int64
		}
		Backlog []struct {
			K string
			N int64
		}
		StatusCounts []struct{ K string } `json:"status_counts"`
	}
	data(t, e.expect(t, "admin", "GET", "/admin/dashboard", nil, 200), &d)
	if d.PRCount == 0 || len(d.Daily) != 30 || len(d.StatusCounts) == 0 || len(d.Backlog) == 0 {
		t.Fatalf("看板数据不全：%+v", d)
	}
	if last := d.Daily[29]; last.K != time.Now().Format("2006-01-02") || last.N < 1 {
		t.Fatalf("近 30 天的最后一天应该是今天且至少 1 张，实际 %+v", last)
	}
}

// 我已审批：只有本人批过的，带结果和意见；同级别的周八看不到李四批的；不是审批人 403。
func TestApprovalsDone(t *testing.T) {
	e := setup(t)
	type row struct {
		ID      uint64
		Status  int
		Result  int
		Comment string
	}
	first := func(who string) row {
		t.Helper()
		var p struct {
			List  []row
			Total int
		}
		data(t, e.expect(t, who, "GET", "/approvals/done?page=1&size=1", nil, 200), &p)
		if len(p.List) == 0 {
			return row{}
		}
		if len(p.List) != 1 || p.Total < 1 {
			t.Fatalf("size=1 应该只给 1 条：%+v", p)
		}
		return p.List[0]
	}
	id := e.submittedPR(t)
	path := fmt.Sprintf("/purchase-requests/%d", id)
	if first("lisi").ID == id {
		t.Fatal("还没批的不该在已审批里")
	}
	e.expect(t, "lisi", "POST", path+"/approve", map[string]any{"comment": "按标准配置"}, 200)
	if r := first("lisi"); r.ID != id || r.Result != 2 || r.Status != 2 || r.Comment != "按标准配置" {
		t.Fatalf("李四批过的应该排第一：通过、申请还在审批中，实际 %+v", r)
	}
	if first("zhouba").ID == id {
		t.Fatal("周八没批过这张，不该看到")
	}
	e.expect(t, "wangwu", "POST", path+"/reject", map[string]any{"comment": "超预算"}, 200)
	if r := first("wangwu"); r.ID != id || r.Result != 3 || r.Status != 4 {
		t.Fatalf("王五驳回的应该排第一，实际 %+v", r)
	}
	e.expect(t, "zhangsan", "GET", "/approvals/done", nil, 403)
}
