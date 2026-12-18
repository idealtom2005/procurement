// Package agent：采购助手（6-2）。这个文件是工具：给模型的说明书 + 我们自己执行的代码。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"procurement/internal/llm"
	"procurement/internal/model"
	"procurement/internal/rag"
	"procurement/internal/service"
)

// Tool = 说明书（给模型看）+ Run（我们执行）。
// Run 的第二个参数 by 是"当前登录的人"，由 handler 从 JWT 取出来传进来，不是模型给的（第 5 章）。
type Tool struct {
	Def llm.Tool
	Run func(ctx context.Context, by service.Caller, args json.RawMessage) (any, error)
	// NeedsConfirm（第 6 章）：这个工具的结果是"要用户点确认才执行"的草稿。
	// Agent 循环会把结果另推一个 draft 事件给页面画确认卡片；工具自己绝不写库。
	NeedsConfirm bool
}

// Tools 工具箱：按名字找工具。
type Tools struct {
	byName map[string]Tool
	defs   []llm.Tool
}

// Deps 工具要用到的 service：直接复用 6-1 以前写好的业务代码，权限检查也跟着复用。
type Deps struct {
	Materials *service.MaterialService
	Quotes    *service.QuoteService
	PRs       *service.PRService
	Policy    *rag.Retriever // 6-3 制度检索；nil 表示没配向量模型，不提供 search_policy
}

func NewTools(d Deps) *Tools {
	t := &Tools{byName: map[string]Tool{}}
	list := []Tool{searchMaterials(d), priceHistory(d), listRequests(d), draftRequest(d)}
	if d.Policy != nil {
		list = append(list, searchPolicy(d))
	}
	for _, tool := range list {
		t.byName[tool.Def.Function.Name] = tool
		t.defs = append(t.defs, tool.Def)
	}
	return t
}

// NeedsConfirm 这个名字的工具是不是要用户确认。
func (t *Tools) NeedsConfirm(name string) bool { return t.byName[name].NeedsConfirm }

// Defs 所有工具的说明书，每次调模型都带上。
func (t *Tools) Defs() []llm.Tool { return t.defs }

// Execute 执行模型要求的一次调用，结果转成 JSON 字符串交回给模型。
// 出错不返回 error，而是把错误写进结果：模型看到错误可以换个参数再试，或者如实告诉用户（第 7 章）。
func (t *Tools) Execute(ctx context.Context, by service.Caller, call llm.ToolCall) string {
	tool, ok := t.byName[call.Function.Name]
	if !ok {
		return errJSON(fmt.Errorf("没有叫 %s 的工具", call.Function.Name))
	}
	args := json.RawMessage(call.Function.Arguments)
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	// 第 7 章：单个工具最多 10 秒（查库、查 ES 卡住时不拖死整个循环）；工具里 panic 也只算这一次调用失败
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := safeRun(ctx, tool, by, args)
	if err != nil {
		return errJSON(err)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return errJSON(err)
	}
	return string(b)
}

func safeRun(ctx context.Context, tool Tool, by service.Caller, args json.RawMessage) (out any, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "agent tool panic", "tool", tool.Def.Function.Name, "panic", r)
			err = fmt.Errorf("工具内部出错")
		}
	}()
	return tool.Run(ctx, by, args)
}

func errJSON(err error) string {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}

// def 拼一份说明书。参数用 JSON Schema 写：模型按它生成参数。
func def(name, desc, params string) llm.Tool {
	return llm.Tool{Type: "function", Function: llm.FunctionDef{Name: name, Description: desc, Parameters: json.RawMessage(params)}}
}

// ---- 工具 1：搜物料（走 4-9 的 ES 搜索）+ 每个物料的报价均价（走 6-1 的报价，字段权限照旧） ----

func searchMaterials(d Deps) Tool {
	return Tool{
		Def: def("search_materials",
			"按关键字搜索公司物料目录，返回最匹配的最多 5 个物料：id、名称、规格、单位、当前各家报价的均价和报价家数。"+
				"用户提到要买的东西、或者需要物料 id 时先调这个。",
			`{"type":"object","properties":{"keyword":{"type":"string","description":"物料关键字，如 显示器、27寸显示器、A4 打印纸"}},"required":["keyword"]}`),
		Run: func(ctx context.Context, by service.Caller, args json.RawMessage) (any, error) {
			var in struct {
				Keyword string `json:"keyword"`
			}
			if err := json.Unmarshal(args, &in); err != nil || in.Keyword == "" {
				return nil, fmt.Errorf("参数要有 keyword（字符串）")
			}
			list, _, err := d.Materials.Search(ctx, in.Keyword, 1, 5)
			if err != nil {
				return nil, err
			}
			type item struct {
				ID         uint64 `json:"id"`
				Name       string `json:"name"`
				Spec       string `json:"spec"`
				Unit       string `json:"unit"`
				AvgPrice   string `json:"avg_price,omitempty"` // 没人报价时为空，不能申请
				QuoteCount int    `json:"quote_count"`
			}
			out := []item{}
			for _, m := range list {
				it := item{ID: m.ID, Name: m.Name, Spec: m.Spec, Unit: m.Unit}
				if q, err := d.Quotes.ForMaterial(ctx, by, m.ID); err == nil {
					it.QuoteCount = q.QuoteCount
					if q.AvgPrice != nil {
						it.AvgPrice = q.AvgPrice.StringFixed(2)
					}
				}
				out = append(out, it)
			}
			return out, nil
		},
	}
}

// ---- 工具 2：历史成交价（6-1 的 PriceHistory：申请人、审批人看不到成交给了哪家） ----

func priceHistory(d Deps) Tool {
	return Tool{
		Def: def("get_price_history",
			"查某个物料最近几次的实际成交价（单价、数量、日期）。需要物料 id，不知道 id 先调 search_materials。",
			`{"type":"object","properties":{"material_id":{"type":"integer","description":"物料 id，来自 search_materials 的结果"}},"required":["material_id"]}`),
		Run: func(ctx context.Context, by service.Caller, args json.RawMessage) (any, error) {
			var in struct {
				MaterialID uint64 `json:"material_id"`
			}
			if err := json.Unmarshal(args, &in); err != nil || in.MaterialID == 0 {
				return nil, fmt.Errorf("参数要有 material_id（正整数）")
			}
			list, err := d.Materials.PriceHistory(ctx, by, in.MaterialID)
			if err != nil {
				return nil, err
			}
			if len(list) > 5 {
				list = list[:5] // 只给最近 5 次：结果越长，下一轮发给模型的 token 越多
			}
			return list, nil
		},
	}
}

// ---- 工具 3：采购申请列表（第 5 章）：走 PRService.List，数据权限 VisibleTo 照旧 ----
// 工具没有"查谁的"参数：查谁只看 by（JWT 里的人），模型想查别人也没有参数可填。

var prStatusText = map[model.PRStatus]string{
	model.PRDraft: "草稿", model.PRApproving: "审批中", model.PRApproved: "已批准",
	model.PRRejected: "已驳回", model.PRCancelled: "已撤回", model.PROrdered: "已下单",
}

func listRequests(d Deps) Tool {
	return Tool{
		Def: def("list_purchase_requests",
			"列出当前用户有权限看到的采购申请（最近 10 张）：单号、标题、申请人、总金额、状态、创建日期。"+
				"申请人只能看到自己的申请，审批人看到流转到自己的，管理员、财务看到全部；范围由系统按登录身份决定，不能指定查谁。",
			`{"type":"object","properties":{}}`),
		Run: func(ctx context.Context, by service.Caller, _ json.RawMessage) (any, error) {
			list, total, err := d.PRs.List(ctx, by, 1, 10)
			if err != nil {
				return nil, err
			}
			type item struct {
				PRNo      string `json:"pr_no"`
				Title     string `json:"title"`
				Requester string `json:"requester"`
				Total     string `json:"total_amount"`
				Status    string `json:"status"`
				Created   string `json:"created"`
			}
			out := []item{}
			for _, p := range list {
				out = append(out, item{p.PRNo, p.Title, p.RequesterName, p.TotalAmount.StringFixed(2),
					prStatusText[p.Status], p.CreatedAt.Format("2006-01-02")})
			}
			return map[string]any{"total": total, "items": out}, nil
		},
	}
}

// ---- 工具 4：起草采购申请（第 6 章）：只算不存，页面上用户点"确认提交"才调真正的建单、提交接口 ----

func draftRequest(d Deps) Tool {
	return Tool{
		Def: def("draft_purchase_request",
			"用户要买东西、要发起采购申请时调用：按物料 id 和数量起草一张申请，系统按各家报价均价算预估金额。"+
				"只是草稿，不会保存也不会提交；页面会弹出确认卡片，用户点确认后才真正提交审批。"+
				"物料 id 先用 search_materials 查；用户给了预算就和总额比一下。",
			`{"type":"object","properties":{
				"title":{"type":"string","description":"申请标题，简短，如 研发部采购显示器"},
				"reason":{"type":"string","description":"申请理由，用用户的原话概括"},
				"items":{"type":"array","items":{"type":"object","properties":{
					"material_id":{"type":"integer","description":"物料 id，来自 search_materials"},
					"quantity":{"type":"integer","description":"数量，正整数"}},"required":["material_id","quantity"]}}
			},"required":["title","items"]}`),
		NeedsConfirm: true,
		Run: func(ctx context.Context, by service.Caller, args json.RawMessage) (any, error) {
			var in struct {
				Title  string `json:"title"`
				Reason string `json:"reason"`
				Items  []struct {
					MaterialID uint64 `json:"material_id"`
					Quantity   uint32 `json:"quantity"`
				} `json:"items"`
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, fmt.Errorf("参数格式不对：%v", err)
			}
			input := service.CreatePRInput{Title: in.Title, Reason: in.Reason}
			for _, it := range in.Items {
				input.Items = append(input.Items, service.CreatePRItem{MaterialID: it.MaterialID, Quantity: it.Quantity})
			}
			items, total, err := d.PRs.Preview(ctx, by, input) // 和真正建单同一段校验、算价，只是不写库
			if err != nil {
				return nil, err
			}
			type line struct {
				MaterialID uint64 `json:"material_id"`
				Name       string `json:"name"`
				Quantity   uint32 `json:"quantity"`
				EstPrice   string `json:"est_price"`
				Amount     string `json:"amount"`
			}
			out := struct {
				Title  string `json:"title"`
				Reason string `json:"reason"`
				Items  []line `json:"items"`
				Total  string `json:"total"`
				Status string `json:"status"`
			}{Title: in.Title, Reason: in.Reason, Total: total.StringFixed(2), Status: "草稿，等待用户在页面上确认，尚未提交"}
			for _, it := range items {
				out.Items = append(out.Items, line{it.MaterialID, it.MaterialName, it.Quantity, it.EstPrice.StringFixed(2), it.Amount.StringFixed(2)})
			}
			return out, nil
		},
	}
}

// ---- 工具 5（6-3 第 8 章）：查采购制度。混合检索出最相关的 3 条，带出处交给模型 ----

func searchPolicy(d Deps) Tool {
	return Tool{
		Def: def("search_policy",
			"检索公司《采购管理制度》，返回最相关的 3 条条款原文和出处。用户问审批权限、比价规则、紧急采购、收货付款、礼品廉洁等"+
				"\"公司规定是什么\"的问题时调用。query 要改写成制度里的说法再查（例如用户说\"金额大的单子谁来批\"，"+
				"query 写\"采购申请金额较大时的审批权限和审批人\"）；用户提到条号就带上，如\"第二十条\"。",
			`{"type":"object","properties":{"query":{"type":"string","description":"用制度里的说法写的检索词"}},"required":["query"]}`),
		Run: func(ctx context.Context, by service.Caller, args json.RawMessage) (any, error) {
			var in struct {
				Query string `json:"query"`
			}
			if err := json.Unmarshal(args, &in); err != nil || in.Query == "" {
				return nil, fmt.Errorf("参数要有 query（字符串）")
			}
			hits, err := d.Policy.Search(ctx, in.Query, 3)
			if err != nil {
				return nil, fmt.Errorf("制度检索暂时不可用")
			}
			type item struct {
				Source string `json:"source"` // 《采购管理制度》第十条：回答时照抄这个出处
				Text   string `json:"text"`
			}
			out := make([]item, len(hits))
			var hitLog []string
			for i, h := range hits {
				out[i] = item{Source: h.Source(), Text: h.Text}
				hitLog = append(hitLog, fmt.Sprintf("%s%v", h.Article, h.Ranks))
			}
			// 每次命中了哪几条、各在哪一路排第几（关键字/向量/条号）都进日志：答错时先看这里，分清是检索还是生成的问题
			slog.InfoContext(ctx, "policy search", "query", in.Query, "hits", hitLog)
			return out, nil
		},
	}
}
