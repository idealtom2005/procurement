// ragdemo：6-3 RAG 部分的实验，一章一个子命令。在 projects/procurement 下运行：
//
//	go run ./cmd/ragdemo ch3   第 3 章：同样的问题，不给资料 / 整本制度塞进去 / 只给相关那一条，比 token 和回答
//	go run ./cmd/ragdemo ch4   第 4 章：每 150 字硬切 vs 按条切，看第十条、第十五条被切成什么样
//	go run ./cmd/ragdemo ch5   第 5 章：每块和问题都变成向量，按余弦相似度排；再看"一章一块"排第几
//	go run ./cmd/ragdemo ch5 "问题1" "问题2"   只问自己给的问题，看第十条排第几（试改写问题的效果）
//	go run ./cmd/ragdemo ch7   第 7 章：关键字 / 向量 / 两路 RRF 合并，标准答案各排第几
//	go run ./cmd/ragdemo ch6   第 6 章：先 go run ./cmd/ragindex 建好索引；A 用 ES kNN 查制度，B 1 万个随机向量比精确和近似
package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"procurement/internal/llm"
	"procurement/internal/rag"
)

const policyFile = "docs/policy/procurement_policy.md"

func main() {
	if len(os.Args) < 2 {
		log.Fatal("用法：go run ./cmd/ragdemo ch3")
	}
	switch os.Args[1] {
	case "ch3":
		ch3()
	case "ch4":
		ch4()
	case "ch5":
		ch5()
	case "ch6":
		ch6()
	case "ch7":
		ch7()
	default:
		log.Fatal("不认识的子命令：", os.Args[1])
	}
}

// 第 3 章：三种给法比一比。
func ch3() {
	c := llm.New("https://api.deepseek.com", env("LLM_API_KEY"), "deepseek-flash")
	policy, err := os.ReadFile(policyFile)
	if err != nil {
		log.Fatal(err)
	}
	// 每个问题配上"它真正需要的那一条"，这一章先手工挑；第 4–7 章就是让程序自己挑出来
	cases := []struct{ q, article string }{
		{"采购金额 6 万，要哪些人审批？", "第十条"},
		{"设备坏了急着用，能先买再补申请吗？", "第二十条"},
		{"审批人多久之内要处理完？", "第十二条"},
	}
	const role = "你是公司采购系统里的采购助手，回答不超过三句话。"
	for _, cs := range cases {
		fmt.Printf("\n### 问：%s（答案在%s）\n", cs.q, cs.article)
		show(c, "A 不给资料", role, cs.q)
		show(c, "B 整本制度", role+"\n只根据下面的制度回答，并注明第几条：\n"+string(policy), cs.q)
		show(c, "C 只给那一条", role+"\n只根据下面的制度条款回答，并注明第几条：\n"+article(string(policy), cs.article), cs.q)
	}
}

func show(c *llm.Client, name, system, q string) {
	ans, usage, err := c.Chat(context.Background(), []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: q},
	}, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%-10s 发出 %4d token | %s\n", name, usage.PromptTokens, oneLine(ans.Content))
}

// article 从制度里取出某一条（到下一个"第…条"或下一章为止）。
func article(policy, no string) string {
	i := strings.Index(policy, no+" ")
	if i < 0 {
		log.Fatal("制度里没有", no)
	}
	rest := policy[i:]
	end := len(rest)
	for _, mark := range []string{"\n第", "\n## "} {
		if j := strings.Index(rest[1:], mark); j >= 0 && j+1 < end {
			end = j + 1
		}
	}
	return strings.TrimSpace(rest[:end])
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// env 先看环境变量，没有再从当前目录的 .env 里读。
func env(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	data, _ := os.ReadFile(".env")
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), name+"="); ok && v != "" {
			return v
		}
	}
	log.Fatalf("没有 %s：写进 projects/procurement/.env", name)
	return ""
}

// 第 4 章：两种切法比一比。
func ch4() {
	policy, err := os.ReadFile(policyFile)
	if err != nil {
		log.Fatal(err)
	}
	text := string(policy)

	fixed := rag.SplitFixed(text, 150)
	// 每一条的原文，看它是不是完整地落在某一块里
	var broken []string
	for _, a := range regexp.MustCompile(`(?m)^第[一二三四五六七八九十]+条 [^\n]*(\n（[^\n]*)*(\n[^#\n第][^\n]*)*`).FindAllString(text, -1) {
		whole := false
		for _, c := range fixed {
			whole = whole || strings.Contains(c, a)
		}
		if !whole {
			broken = append(broken, strings.Fields(a)[0])
		}
	}
	fmt.Printf("== 每 150 字硬切：%d 块，%d 条被切断：%v\n", len(fixed), len(broken), broken)
	for i, c := range fixed {
		if strings.Contains(c, "先申请、后审批") || strings.HasPrefix(c, "再下单") {
			fmt.Printf("--- 第 %d 块 ---\n%s\n", i+1, c)
		}
	}

	chunks := rag.Split(text, 150)
	fmt.Printf("\n== 按条切（上限 150 字）：%d 块\n", len(chunks))
	maxN, sum := 0, 0
	for _, c := range chunks {
		n := len([]rune(c.Text))
		sum += n
		maxN = max(maxN, n)
	}
	fmt.Printf("平均 %d 字，最长 %d 字\n", sum/len(chunks), maxN)
	for _, c := range chunks {
		if c.Article == "第十条" || c.Article == "第十五条" {
			fmt.Printf("--- %s  出处：%s ---\n%s\n", c.ID, c.Source(), c.Text)
		}
	}
}

const arkURL = "https://ark.cn-beijing.volces.com/api/v3"

// 第 5 章：向量长什么样；同一个意思换个说法，按向量还能不能找到；一章一块排第几。
func ch5() {
	ctx := context.Background()
	emb := rag.NewEmbedder(arkURL, env("EMBED_API_KEY"), env("EMBED_MODEL"), 1024)
	policy, err := os.ReadFile(policyFile)
	if err != nil {
		log.Fatal(err)
	}
	chunks := rag.Split(string(policy), 150)
	vecs := make([][]float32, len(chunks))
	var ch3Text []string // 第三章的四条，拼成"一章一块"做对照
	t0 := time.Now()
	for i, c := range chunks {
		if vecs[i], err = emb.Embed(ctx, c.Text); err != nil {
			log.Fatal(err)
		}
		if c.Chapter == "第三章 审批权限" {
			ch3Text = append(ch3Text, strings.TrimPrefix(c.Text, c.Chapter+" "))
		}
	}
	whole, err := emb.Embed(ctx, "第三章 审批权限 "+strings.Join(ch3Text, "\n"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("== %d 块全部向量化，用时 %.1fs。第十条的向量：%d 个数，前 5 个 %.4f，长度 %.4f\n",
		len(chunks), time.Since(t0).Seconds(), len(vecs[9]), vecs[9][:5], math.Sqrt(dot(vecs[9], vecs[9])))

	// 每个问题的标准答案在第几条（""表示制度里没有）
	cases := []struct{ q, want string }{
		{"6 万的采购要谁批？", "第十条"},
		{"金额大的单子谁来批", "第十条"},
		{"设备坏了急着用，能先买吗", "第二十条"},
		{"供应商送的购物卡能收吗", "第二十一条"},
		{"公司年会在哪里开", ""},
	}
	if len(os.Args) > 2 { // 自定义问题：都看第十条排第几
		cases = cases[:0]
		for _, q := range os.Args[2:] {
			cases = append(cases, struct{ q, want string }{q, "第十条"})
		}
	}
	for _, cs := range cases {
		q := cs.q
		qv, err := emb.Embed(ctx, q)
		if err != nil {
			log.Fatal(err)
		}
		type hit struct {
			src   string
			score float64
		}
		hits := make([]hit, len(chunks))
		for i := range chunks {
			hits[i] = hit{chunks[i].Source(), rag.Cosine(qv, vecs[i])}
		}
		sort.Slice(hits, func(a, b int) bool { return hits[a].score > hits[b].score })
		fmt.Printf("\n问：%s\n", q)
		for i := 0; i < 3; i++ {
			fmt.Printf("  %d. %-22s %.3f\n", i+1, hits[i].src, hits[i].score)
		}
		for i, h := range hits {
			if cs.want != "" && h.src == "《采购管理制度》"+cs.want {
				fmt.Printf("  标准答案 %s 排第 %d，%.3f\n", cs.want, i+1, h.score)
			}
		}
		fmt.Printf("  最后一名：%s %.3f\n", hits[len(hits)-1].src, hits[len(hits)-1].score)
		if strings.Contains(q, "批") {
			w := rag.Cosine(qv, whole)
			rank := 1
			for _, h := range hits {
				if h.src != "《采购管理制度》第十条" && h.score > w {
					rank++
				}
			}
			fmt.Printf("  对照：第三章四条合成一块 %.3f（换掉第十条的话排第 %d）\n", w, rank)
		}
	}
	fmt.Println("\n关键字对照：\"金额大的单子谁来批\"里的词在第十条里出现了吗？")
	for _, w := range []string{"金额大", "单子", "谁来批", "审批", "总额"} {
		fmt.Printf("  %-4s %v\n", w, strings.Contains(chunks[9].Text, w))
	}
}

func dot(a, b []float32) float64 {
	s := 0.0
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// 第 6 章
func ch6() {
	ctx := context.Background()
	emb := rag.NewEmbedder(arkURL, env("EMBED_API_KEY"), env("EMBED_MODEL"), 1024)

	// A：真实制度。问题先向量化，再让 ES 找最近的 3 块
	store := rag.NewStore("http://127.0.0.1:9200", "policy_chunk", 1024)
	fmt.Println("== A：ES kNN 查制度（k=3, num_candidates=10）")
	for _, q := range []string{"6 万的采购要谁批？", "设备坏了急着用，能先买吗", "供应商送的购物卡能收吗"} {
		t0 := time.Now()
		qv, err := emb.Embed(ctx, q)
		if err != nil {
			log.Fatal(err)
		}
		t1 := time.Now()
		hits, took, err := store.KNN(ctx, qv, 3, 10)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("问：%s（向量化 %dms；检索 %dms，其中 ES 内部 %dms）\n", q, t1.Sub(t0).Milliseconds(), time.Since(t1).Milliseconds(), took)
		for i, h := range hits {
			fmt.Printf("  %d. %-20s ES 分数 %.3f → 余弦 %.3f\n", i+1, h.Source(), h.Score, 2*h.Score-1)
		}
	}

	// B：1 万个随机向量（256 维），精确 vs 近似
	n, _ := strconv.Atoi(cmp.Or(os.Getenv("BENCH_N"), "10000"))
	const dims, queries, k = 256, 50, 3
	bench := rag.NewStore("http://127.0.0.1:9200", "policy_bench", dims)
	if err := bench.Recreate(ctx); err != nil {
		log.Fatal(err)
	}
	defer bench.Delete(ctx)
	t0 := time.Now()
	for start := 0; start < n; start += 1000 {
		chunks := make([]rag.Chunk, 1000)
		vecs := make([][]float32, 1000)
		for i := range chunks {
			chunks[i] = rag.Chunk{ID: fmt.Sprint(start + i), Article: fmt.Sprint(start + i)}
			vecs[i] = randVec(dims)
		}
		if err := bench.Bulk(ctx, chunks, vecs); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("\n== B：写入 %d 个随机向量（%d 维），用时 %.1fs（含建 HNSW 图）\n", n, dims, time.Since(t0).Seconds())

	qs := make([][]float32, queries)
	truth := make([]map[string]bool, queries)
	exactMs := 0
	for i := range qs {
		qs[i] = randVec(dims)
		hits, took, err := bench.Exact(ctx, qs[i], k)
		if err != nil {
			log.Fatal(err)
		}
		exactMs += took
		truth[i] = map[string]bool{}
		for _, h := range hits {
			truth[i][h.ID] = true
		}
	}
	fmt.Printf("ES 内部耗时，%d 个问题平均：\n精确（挨个算 %d 个）：%.1fms，召回率 100%%（定义如此）\n", queries, n, float64(exactMs)/queries)
	for _, nc := range []int{10, 50, 200, 1000} {
		ms, found := 0, 0
		for i, q := range qs {
			hits, took, err := bench.KNN(ctx, q, k, nc)
			if err != nil {
				log.Fatal(err)
			}
			ms += took
			for _, h := range hits {
				if truth[i][h.ID] {
					found++
				}
			}
		}
		fmt.Printf("kNN num_candidates=%-4d：%.1fms，召回率 %.0f%%（真正最近的 %d 个里找到几个）\n",
			nc, float64(ms)/queries, 100*float64(found)/float64(queries*k), k)
	}
}

// randVec 随机方向的单位向量。
func randVec(d int) []float32 {
	v := make([]float32, d)
	var sum float64
	for i := range v {
		x := rand.NormFloat64()
		v[i] = float32(x)
		sum += x * x
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(sum))
	}
	return v
}

// 第 7 章：同一批问题，三种检索里标准答案各排第几。
func ch7() {
	ctx := context.Background()
	emb := rag.NewEmbedder(arkURL, env("EMBED_API_KEY"), env("EMBED_MODEL"), 1024)
	store := rag.NewStore("http://127.0.0.1:9200", "policy_chunk", 1024)
	cases := []struct{ q, want string }{
		{"6 万的采购要谁批？", "第十条"},
		{"金额大的单子谁来批", "第十条"},
		{"采购申请金额较大时，审批权限和审批人是怎么规定的", "第十条"}, // 上一句改写成制度里的说法（第 5 章）
		{"按申请总额分级审批", "第十条"},
		{"第二十条说了什么", "第二十条"},
		{"5000 元以下的紧急采购", "第二十条"},
		{"设备坏了急着用，能先买吗", "第二十条"},
		{"单个物料超过 2 万要几家报价", "第十六条"},
		{"供应商送的购物卡能收吗", "第二十一条"},
	}
	rank := func(list []rag.Hit, want string) string {
		for i, h := range list {
			if h.Article == want {
				return fmt.Sprint(i + 1)
			}
		}
		return "没找到"
	}
	fmt.Printf("%-24s %-8s %-6s %-6s %s\n", "问题", "标准答案", "关键字", "向量", "合并（前 3 名，括号里是 关键字/向量/条号 名次）")
	for _, cs := range cases {
		kw, _, err := store.Keyword(ctx, cs.q, 25)
		if err != nil {
			log.Fatal(err)
		}
		qv, err := emb.Embed(ctx, cs.q)
		if err != nil {
			log.Fatal(err)
		}
		vec, _, err := store.KNN(ctx, qv, 25, 100)
		if err != nil {
			log.Fatal(err)
		}
		var exact []rag.Hit
		if a := regexp.MustCompile(`第[一二三四五六七八九十百]+条`).FindString(cs.q); a != "" {
			exact, _, _ = store.ByArticle(ctx, a) // 和 Retriever.Search 一样：问题里写了条号，加一路精确匹配
		}
		fused := rag.RRF(kw, vec, exact)
		var top []string
		for _, f := range fused[:3] {
			top = append(top, fmt.Sprintf("%s(%s/%s/%s)", f.Article, dash(f.Ranks[0]), dash(f.Ranks[1]), dash(f.Ranks[2])))
		}
		fr := "没找到"
		for i, f := range fused {
			if f.Article == cs.want {
				fr = fmt.Sprint(i + 1)
				break
			}
		}
		fmt.Printf("%-24s %-8s %-6s %-6s 第 %s 名；%s\n", cs.q, cs.want, rank(kw, cs.want), rank(vec, cs.want), fr, strings.Join(top, " "))
		if cs.q == "第二十条说了什么" {
			fmt.Printf("    （BM25 原始分数：第 1 名 %.2f，第 2 名 %.2f；向量第 1 名 %.3f。两种分数不是一个量纲）\n", kw[0].Score, kw[1].Score, vec[0].Score)
		}
	}

	// 两路串行 vs 并发
	r := rag.NewRetriever(store, emb)
	q := "设备坏了急着用，能先买吗"
	t0 := time.Now()
	_, _, _ = store.Keyword(ctx, q, 10)
	v, _ := emb.Embed(ctx, q)
	_, _, _ = store.KNN(ctx, v, 10, 100)
	serial := time.Since(t0)
	t1 := time.Now()
	fused, err := r.Search(ctx, q, 3)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\n两路串行 %dms，并发（Retriever.Search）%dms；结果：", serial.Milliseconds(), time.Since(t1).Milliseconds())
	for _, f := range fused {
		fmt.Printf("%s %.4f  ", f.Source(), f.Score)
	}
	fmt.Println()
}

func dash(n int) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprint(n)
}
