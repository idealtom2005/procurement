// toolsdemo：第 3 章的实验。张三问"显示器现在大概多少钱"，看一次 function calling 的完整来回：
//  1. 不给工具：模型只能说不知道
//  2. 给工具：模型不回答，而是回一个 tool_calls（函数名 + 参数）
//  3. 我们执行工具，把结果作为 role=tool 的消息追加进去，再调一次模型
//  4. 模型根据真实数据回答
//
// 要先起 MySQL 和 ES。在 projects/procurement 下运行：go run ./cmd/toolsdemo
package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"

	"procurement/internal/agent"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/llm"
	"procurement/internal/model"
	"procurement/internal/repository"
	"procurement/internal/search"
	"procurement/internal/service"
)

const system = "你是公司的采购助手。回答简短。公司数据只能通过工具查，查不到就说不知道，不许编价格。"

func main() {
	ctx := context.Background()
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatal(err)
	}
	cfg.MySQL.SQLLog = false
	gdb, err := db.Open(cfg.MySQL, slog.Default())
	if err != nil {
		log.Fatal(err)
	}
	materialRepo := repository.NewMaterialRepository(gdb)
	quoteRepo := repository.NewQuoteRepository(gdb)
	tools := agent.NewTools(agent.Deps{
		Materials: service.NewMaterialService(gdb, materialRepo, search.New(cfg.ES.Addr, cfg.ES.Index)),
		Quotes:    service.NewQuoteService(quoteRepo, repository.NewUserRepository(gdb), materialRepo),
	})

	// 当前登录的人：张三（申请人）。真实接口里从 JWT 取
	var zhangsan struct{ ID uint64 }
	gdb.Table("user").Select("id").Where("username = ?", "zhangsan").Scan(&zhangsan)
	by := service.Caller{ID: zhangsan.ID, Role: model.RoleRequester}

	c := llm.New("https://api.deepseek.com", apiKey(), "deepseek-flash")
	msgs := []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "显示器现在各家报价平均多少钱一台？"},
	}

	fmt.Println("== 1. 不给工具")
	ans, _, err := c.Chat(ctx, msgs, nil)
	must(err)
	fmt.Println("答：", ans.Content)

	fmt.Println("\n== 2. 给工具（说明书和对话一起发过去）")
	ans, usage, err := c.Chat(ctx, msgs, tools.Defs())
	must(err)
	fmt.Printf("模型回的 content：%q\n", ans.Content)
	for _, tc := range ans.ToolCalls {
		fmt.Printf("模型回的 tool_calls：id=%s  %s(%s)\n", tc.ID, tc.Function.Name, tc.Function.Arguments)
	}
	fmt.Printf("（这次发了 %d token：工具说明书也算 token）\n", usage.PromptTokens)
	if len(ans.ToolCalls) == 0 {
		log.Fatal("模型没有调工具")
	}

	fmt.Println("\n== 3. 我们执行工具（用张三的身份），结果追加成 role=tool 的消息")
	msgs = append(msgs, ans) // 模型那条带 tool_calls 的回答也要放进历史，下一次它才知道自己调过什么
	for _, tc := range ans.ToolCalls {
		result := tools.Execute(ctx, by, tc)
		fmt.Printf("%s 的结果：%s\n", tc.Function.Name, cut(result, 400))
		msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: result})
	}

	fmt.Printf("\n== 4. 再调一次模型（现在一共 %d 条消息）\n", len(msgs))
	ans, _, err = c.Chat(ctx, msgs, tools.Defs())
	must(err)
	fmt.Println("答：", ans.Content)
	for _, tc := range ans.ToolCalls {
		fmt.Printf("它还想调：%s(%s)  ← 一次办不完，要循环（第 4 章）\n", tc.Function.Name, tc.Function.Arguments)
	}
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func apiKey() string {
	if k := os.Getenv("LLM_API_KEY"); k != "" {
		return k
	}
	data, _ := os.ReadFile(".env")
	for _, line := range strings.Split(string(data), "\n") {
		if k, ok := strings.CutPrefix(strings.TrimSpace(line), "LLM_API_KEY="); ok && k != "" {
			return k
		}
	}
	log.Fatal("没有 LLM_API_KEY：写进 projects/procurement/.env")
	return ""
}
