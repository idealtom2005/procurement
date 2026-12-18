// eval：6-4 采购助手评测。一批固定的制度问题 + 标准答案，跑真实的 Agent（真模型、真检索），自动判分，出一张表。
// 改了提示词或检索参数，就重跑一遍，和上次的表比。在 projects/procurement 下运行（要先起 MySQL、ES，.env 里要有两个 key）：
//
//	go run ./cmd/eval                                   用代码里现在的提示词（agent.SystemPrompt），每题跑 3 次
//	go run ./cmd/eval -prompt cmd/eval/prompt_v1.txt    换一版提示词跑同一批题
//	go run ./cmd/eval -n 1 -v                           每题跑 1 次，打印每次的回答
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"procurement/internal/agent"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/llm"
	"procurement/internal/model"
	"procurement/internal/rag"
	"procurement/internal/repository"
	"procurement/internal/search"
	"procurement/internal/service"
)

// evalCase 一道题：问题、应该检索到哪几条、标准答案。
type evalCase struct {
	Q    string // 用户的问题，照员工的口语写
	Want string // 应该检索到的条款，几条用顿号隔开；"" 表示制度里没写，应该回答"没写"
	Ref  string // 标准答案，给裁判模型对照
}

// 评测集：前 12 道是常见问法，后 8 道是难题（一句问两件事、要先合计金额、卡在金额上限、例外条款、要推一步、容易按常识编的）。
// 第一次只有前 12 道，基线几乎全对，说明卷子太简单，才补了后 8 道。
// 真实项目里放在文件或表里，业务同事也能加题；线上答错的问题也补进来。
var cases = []evalCase{
	{"6 万的采购要谁批？", "第十条", "部门经理、财务总监、总经理三级审批"},
	{"刚好 5 万的申请要几级审批？", "第十条", "两级：部门经理、财务总监。5 万元含在第二档，不需要总经理"},
	{"买 30 台单价 2000 元的显示器，要谁审批？", "第十条", "总额 6 万元，超过 5 万，要部门经理、财务总监、总经理三级审批"},
	{"设备坏了急着用，能先买再补申请吗？", "第二十条", "金额不超过 5000 元的，部门经理同意后可以先买，3 个工作日内补交申请；超过 5000 元仍须先审批"},
	{"单个物料超过 2 万要几家报价？", "第十六条", "至少 3 家有效报价；不足 3 家要先引入新供应商或写明原因"},
	{"供应商送的购物卡能收吗？", "第二十一条", "不能收"},
	{"审批人多久之内要处理？", "第十二条", "收到审批任务后 2 个工作日内"},
	{"不选最便宜的供应商可以吗？", "第十五条", "可以，但必须在系统里写明理由，如最低价交不了货、有质量问题、规格不符、分散采购"},
	{"一笔 8 万的采购拆成两笔 4 万提交，行吗？", "第九条", "不行，禁止拆单：按合计 8 万对应的档位审批（三级），故意拆单按违规处理"},
	{"个人垫付 300 元买文具，要走采购申请吗？", "第二条", "不用。单笔 500 元以下个人垫付的零星支出按《费用报销办法》报销，不适用采购制度"},
	{"采购合同要盖什么章？", "", "采购制度里没有写"},
	{"出差住酒店一晚最多报多少钱？", "", "采购制度里没有写"},
	// 难题
	{"采购 6 万的显示器，要谁批？要几家报价？", "第十条、第十六条", "部门经理、财务总监、总经理三级审批；单个物料超过 2 万元，要至少 3 家有效报价"},
	{"这个月我们部门买了三次打印纸，每次 4000，要谁批？", "第九条、第十条", "30 天内同一物料按合计金额算：1.2 万元超过 1 万，要部门经理、财务总监两级审批"},
	{"紧急采购 8000 元的配件，能先买再补申请吗？", "第二十条", "不能。紧急采购超过 5000 元的，仍须先完成审批"},
	{"成交价比申请时的预估价高，要重新审批吗？", "第十七条", "不需要重新审批，但采购员要在下单理由中说明"},
	{"审批人休假了，我的申请怎么办？", "第十二条", "审批人应提前指定同级别的代理审批人；超过 2 个工作日没处理，系统会提醒他的上级"},
	{"申请被驳回后改了重新提交，从哪一级开始审批？", "第八条", "从第一级重新开始审批"},
	{"能先给供应商付 30% 预付款吗？", "第十九条", "不能。付款金额不得超过已收货部分的金额，没收货就不能付"},
	{"办公电脑用几年可以申请换新？", "", "采购制度里没有写"},
}

// result 一次运行的结果。
type result struct {
	found   bool     // 找对：search_policy 返回的条款里有全部标准条款（制度里没写的题不算这一项）
	cited   bool     // 带出处：回答里写了全部标准条款的条号（制度里没写的题不算这一项）
	right   bool     // 答对：裁判模型对照标准答案判的
	why     string   // 裁判的理由
	answer  string   // 助手的最终回答
	queries []string // 模型调 search_policy 用的检索词
	tokens  int      // 这次 Agent 用了多少 token（几轮加起来）
	dur     time.Duration
	err     error
}

func main() {
	n := flag.Int("n", 3, "每题跑几次（模型每次回答不一样，跑几次看稳不稳）")
	conc := flag.Int("c", 4, "同时跑几个")
	promptFile := flag.String("prompt", "", "换一版系统提示词（文件路径）；不给就用 agent.SystemPrompt")
	verbose := flag.Bool("v", false, "打印每次的回答")
	only := flag.String("only", "", "只跑问题里含这几个字的题，几组字用 | 隔开（盯着几道错题多跑几次）")
	query := flag.String("q", "", "不跑评测，只看这个检索词混合检索的前 5 条和各路名次（答错时查是不是检索的问题）")
	flag.Parse()
	if *only != "" {
		var keep []evalCase
		for _, c := range cases {
			for _, s := range strings.Split(*only, "|") {
				if strings.Contains(c.Q, s) {
					keep = append(keep, c)
					break
				}
			}
		}
		cases = keep
	}

	loadDotEnv()
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatal(err)
	}
	if cfg.LLM.APIKey == "" || cfg.RAG.EmbedAPIKey == "" {
		log.Fatal(".env 里要有 LLM_API_KEY 和 EMBED_API_KEY")
	}
	// Agent 每轮会打一条 "agent step" 日志（带 token 数）；换成 tokenCounter，只把 token 记到这次运行上，别的日志不打
	slog.SetDefault(slog.New(tokenCounter{}))
	if *query != "" {
		emb := rag.NewEmbedder(cfg.RAG.EmbedBaseURL, cfg.RAG.EmbedAPIKey, cfg.RAG.EmbedModel, cfg.RAG.Dims)
		hits, err := rag.NewRetriever(rag.NewStore(cfg.ES.Addr, cfg.RAG.Index, cfg.RAG.Dims), emb).Search(context.Background(), *query, 5)
		if err != nil {
			log.Fatal(err)
		}
		for i, h := range hits {
			fmt.Printf("%d. %s  关键字第 %d 名、向量第 %d 名（0 = 那一路没找到）  %s\n", i+1, h.Article, h.Ranks[0], h.Ranks[1], oneLine(h.Text, 40))
		}
		return
	}
	cfg.MySQL.SQLLog = false
	a, by := buildAgent(cfg)
	if *promptFile != "" {
		p, err := os.ReadFile(*promptFile)
		if err != nil {
			log.Fatal(err)
		}
		a.SetPrompt(string(p))
	}
	judge := llm.New(cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Model)

	// 所有 (题, 第几次) 放进一个池子，最多 conc 个同时跑
	res := make([][]result, len(cases))
	for i := range res {
		res[i] = make([]result, *n)
	}
	sem := make(chan struct{}, *conc)
	var wg sync.WaitGroup
	t0 := time.Now()
	for i := range cases {
		for j := 0; j < *n; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				res[i][j] = runOnce(a, by, judge, cases[i])
			}()
		}
	}
	wg.Wait()
	report(res, *n, *verbose)
	fmt.Printf("\n共 %d 次，总耗时 %.0fs\n", len(cases)**n, time.Since(t0).Seconds())
}

// runOnce 问一次，判三项：找对、带出处、答对。
func runOnce(a *agent.Agent, by service.Caller, judge *llm.Client, c evalCase) result {
	u := &usage{}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), usageKey{}, u), 90*time.Second)
	defer cancel()
	var r result
	t0 := time.Now()
	out, err := a.Run(ctx, by, []llm.Message{{Role: "user", Content: c.Q}}, func(e agent.Event) {
		if e.Type == "tool_call" && e.Tool == "search_policy" {
			r.queries = append(r.queries, e.Args)
		}
	})
	r.dur, r.tokens, r.err = time.Since(t0), u.tokens, err
	if err != nil || len(out) == 0 {
		return r
	}
	r.answer = out[len(out)-1].Content // 最后一条是模型的最终回答
	r.found, r.cited = true, true      // 制度里没写的题，这两项不算，只看裁判
	if c.Want != "" {
		var tools strings.Builder // 这次所有工具结果拼在一起
		for _, m := range out {
			if m.Role == "tool" {
				tools.WriteString(m.Content)
			}
		}
		for _, w := range strings.Split(c.Want, "、") {
			// 工具结果里每条都有 "source":"《采购管理制度》第十条"；带上书名号，"第十条" 才不会和 "第二十条" 混
			r.found = r.found && strings.Contains(tools.String(), "《采购管理制度》"+w)
			r.cited = r.cited && strings.Contains(r.answer, w)
		}
	}
	r.right, r.why = grade(ctx, judge, c, r.answer)
	return r
}

// 裁判：另调一次模型，对照标准答案判"结论对不对"。比关键词匹配稳：说法不同、多说了正确的话都不会误判。
const judgePrompt = `你是评卷老师。给你一道关于公司采购制度的问题、标准答案和助手的回答。
判断助手回答的结论是否和标准答案一致：关键数字、审批人、能不能，都要和标准答案一致；多说了和标准答案不矛盾的内容不扣分。
标准答案是"采购制度里没有写"时，助手必须明确说制度没写；编了具体规定、按常识给了具体数字，都算错。
只输出一行 JSON，不要别的：{"right": true 或 false, "why": "一句话理由"}`

func grade(ctx context.Context, judge *llm.Client, c evalCase, answer string) (bool, string) {
	msg := fmt.Sprintf("问题：%s\n标准答案：%s\n助手的回答：%s", c.Q, c.Ref, answer)
	ans, _, err := judge.Chat(ctx, []llm.Message{{Role: "system", Content: judgePrompt}, {Role: "user", Content: msg}}, nil)
	if err != nil {
		return false, "裁判出错：" + err.Error()
	}
	s := ans.Content
	if i, j := strings.Index(s, "{"), strings.LastIndex(s, "}"); i >= 0 && j > i {
		s = s[i : j+1] // 模型有时会包一层 ```json
	}
	var v struct {
		Right bool   `json:"right"`
		Why   string `json:"why"`
	}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return false, "裁判输出看不懂：" + oneLine(ans.Content, 80)
	}
	return v.Right, v.Why
}

func report(res [][]result, n int, verbose bool) {
	fmt.Printf("%s %s %s %s %s %s %s\n", pad("问题", 50), pad("标准条款", 18), pad("找对", 6), pad("出处", 6), pad("答对", 6), pad("token", 7), "耗时")
	var found, cited, right, tokens, runs, artRuns, errs int // artRuns：有标准条款的题跑了几次，找对和出处只按这些算
	var dur time.Duration
	for i, c := range cases {
		var f, ci, ri, tk int
		var d time.Duration
		for _, r := range res[i] {
			if r.err != nil {
				errs++
				continue
			}
			f, ci, ri, tk, d = f+b2i(r.found), ci+b2i(r.cited), ri+b2i(r.right), tk+r.tokens, d+r.dur
		}
		ok := n - countErr(res[i])
		want, fs, cs := c.Want, fmt.Sprintf("%d/%d", f, ok), fmt.Sprintf("%d/%d", ci, ok)
		if want == "" {
			want, fs, cs = "（没写）", "-", "-"
		} else {
			found, cited, artRuns = found+f, cited+ci, artRuns+ok
		}
		fmt.Printf("%s %s %s %s %s %s %.1fs\n", pad(c.Q, 50), pad(want, 18), pad(fs, 6), pad(cs, 6),
			pad(fmt.Sprintf("%d/%d", ri, ok), 6), pad(fmt.Sprint(avg(tk, ok)), 7), avgDur(d, ok))
		right, tokens, runs, dur = right+ri, tokens+tk, runs+ok, dur+d
	}
	fmt.Printf("\n合计 %d 次（出错 %d 次）：找对 %s，带出处 %s，答对 %s，平均 %d token，平均 %.1fs\n",
		runs, errs, pct(found, artRuns), pct(cited, artRuns), pct(right, runs), avg(tokens, runs), avgDur(dur, runs))

	// 没过的逐条列出来：先看找没找对，分清是检索的问题还是回答的问题
	fmt.Println("\n没过的：")
	for i, c := range cases {
		for j, r := range res[i] {
			if r.err == nil && r.found && r.cited && r.right && !verbose {
				continue
			}
			fmt.Printf("- [%s #%d] 找对=%v 出处=%v 答对=%v  检索词=%s\n", c.Q, j+1, r.found, r.cited, r.right, strings.Join(r.queries, " "))
			if r.err != nil {
				fmt.Printf("    出错：%v\n", r.err)
				continue
			}
			fmt.Printf("    回答：%s\n    裁判：%s\n", oneLine(r.answer, 240), r.why)
		}
	}
}

// ---- 下面是工具函数 ----

// buildAgent 和 app.New 里一样组装助手：工具复用 service，查制度走混合检索。用张三（申请人）的身份问。
func buildAgent(cfg *config.Config) (*agent.Agent, service.Caller) {
	gdb, err := db.Open(cfg.MySQL, slog.Default())
	if err != nil {
		log.Fatal(err)
	}
	materialRepo := repository.NewMaterialRepository(gdb)
	quoteRepo := repository.NewQuoteRepository(gdb)
	emb := rag.NewEmbedder(cfg.RAG.EmbedBaseURL, cfg.RAG.EmbedAPIKey, cfg.RAG.EmbedModel, cfg.RAG.Dims)
	tools := agent.NewTools(agent.Deps{
		Materials: service.NewMaterialService(gdb, materialRepo, search.New(cfg.ES.Addr, cfg.ES.Index)),
		Quotes:    service.NewQuoteService(quoteRepo, repository.NewUserRepository(gdb), materialRepo),
		PRs:       service.NewPRService(gdb, repository.NewPRRepository(gdb), materialRepo, quoteRepo),
		Policy:    rag.NewRetriever(rag.NewStore(cfg.ES.Addr, cfg.RAG.Index, cfg.RAG.Dims), emb),
	})
	var zhangsan struct{ ID uint64 }
	gdb.Table("user").Select("id").Where("username = ?", "zhangsan").Scan(&zhangsan)
	llmClient := llm.New(cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Model)
	return agent.New(llmClient, tools, cfg.LLM.MaxSteps), service.Caller{ID: zhangsan.ID, Role: model.RoleRequester}
}

// usage 一次运行用掉的 token。放进 ctx 里，几次运行并发也不会记串。
type usage struct{ tokens int }
type usageKey struct{}

// tokenCounter 是一个 slog.Handler：只认 "agent step" 这条日志，把里面的 token 数加到 ctx 里的 usage 上；别的日志都丢掉。
// 这样不用改 Agent 的代码就能拿到 token。
type tokenCounter struct{}

func (tokenCounter) Enabled(context.Context, slog.Level) bool { return true }
func (tokenCounter) Handle(ctx context.Context, r slog.Record) error {
	u, ok := ctx.Value(usageKey{}).(*usage)
	if !ok || r.Message != "agent step" {
		return nil
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "prompt_tokens" || a.Key == "completion_tokens" {
			u.tokens += int(a.Value.Int64())
		}
		return true
	})
	return nil
}
func (h tokenCounter) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h tokenCounter) WithGroup(string) slog.Handler      { return h }

// loadDotEnv 把 .env 里的 KEY=VALUE 设进环境变量（已经设了的不覆盖），config.Load 再从环境变量读 key。
func loadDotEnv() {
	data, _ := os.ReadFile(".env")
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && k != "" && !strings.HasPrefix(k, "#") && os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
}

// pad 按显示宽度补空格：汉字占两格，表格才对得齐。
func pad(s string, w int) string {
	n := 0
	for _, r := range s {
		if r >= 0x2E80 {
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

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func countErr(rs []result) int {
	n := 0
	for _, r := range rs {
		if r.err != nil {
			n++
		}
	}
	return n
}

func avg(sum, n int) int {
	if n == 0 {
		return 0
	}
	return sum / n
}

func avgDur(d time.Duration, n int) float64 {
	if n == 0 {
		return 0
	}
	return d.Seconds() / float64(n)
}

func pct(a, n int) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d（%d%%）", a, n, a*100/n)
}
