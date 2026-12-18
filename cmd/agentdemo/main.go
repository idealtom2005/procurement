// agentdemo：第 7 章的实验。故意制造几种故障，看 Agent 怎么兜住：
//
//	go run ./cmd/agentdemo toolerr   工具报错：起草一个不存在的物料
//	go run ./cmd/agentdemo maxsteps  最大轮数设成 2：第 2 轮不给工具，逼它直接回答
//	go run ./cmd/agentdemo timeout   整次对话限 2 秒
//	go run ./cmd/agentdemo badkey    key 错了（401，不重试）
//	go run ./cmd/agentdemo down      模型接口连不上（网络错误，重试一次）
//
// 要先起 MySQL 和 ES。在 projects/procurement 下运行。
package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"
	"time"

	"procurement/internal/agent"
	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/llm"
	"procurement/internal/model"
	"procurement/internal/repository"
	"procurement/internal/search"
	"procurement/internal/service"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("用法：go run ./cmd/agentdemo toolerr|maxsteps|timeout|badkey|down")
	}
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
		PRs:       service.NewPRService(gdb, repository.NewPRRepository(gdb), materialRepo, quoteRepo),
	})
	var zhangsan struct{ ID uint64 }
	gdb.Table("user").Select("id").Where("username = ?", "zhangsan").Scan(&zhangsan)
	by := service.Caller{ID: zhangsan.ID, Role: model.RoleRequester}

	base, key, steps, limit := "https://api.deepseek.com", apiKey(), 6, 90*time.Second
	q := "2K IPS 的 27 寸显示器最近几次成交价多少？比现在报价均价高还是低？"
	switch os.Args[1] {
	case "toolerr":
		q = "物料 id 99999999 买 5 个，id 我确定，不用搜，直接调起草工具"
	case "maxsteps":
		steps = 2 // 这个问题正常要 3 轮：搜物料 → 查历史价 → 回答
	case "timeout":
		limit = 2 * time.Second
	case "badkey":
		key = "sk-wrong"
	case "down":
		base = "http://127.0.0.1:1" // 没有服务在这个端口：连接被拒绝
	}

	a := agent.New(llm.New(base, key, cfg.LLM.Model), tools, steps)
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	t0 := time.Now()
	fmt.Println("问：", q)
	_, err = a.Run(ctx, by, []llm.Message{{Role: "user", Content: q}}, func(e agent.Event) {
		switch e.Type {
		case "delta":
			fmt.Print(e.Text)
		case "tool_call":
			fmt.Printf("\n%5.2fs 调 %s(%s)\n", time.Since(t0).Seconds(), e.Tool, e.Args)
		case "tool_result":
			fmt.Printf("%5.2fs 结果 %s\n", time.Since(t0).Seconds(), e.Text)
		}
	})
	fmt.Printf("\n%5.2fs Run 返回 err = %v\n", time.Since(t0).Seconds(), err)
}

// apiKey 先看环境变量，没有就读 .env（和 llmdemo 一样，key 不进代码、不进 git）。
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
