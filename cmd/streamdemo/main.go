// streamdemo：第 2 章的实验。同一个问题，比较"等整段"和"流式"用户多久能看到第一个字。
//
// 在 projects/procurement 下运行：go run ./cmd/streamdemo
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"procurement/internal/llm"
)

func main() {
	c := llm.New("https://api.deepseek.com", apiKey(), "deepseek-flash")
	msgs := []llm.Message{
		{Role: "system", Content: "你是公司的采购助手。"},
		{Role: "user", Content: "用 5 条要点介绍企业采购从申请到付款的流程。"},
	}
	ctx := context.Background()

	start := time.Now()
	ans, _, err := c.Chat(ctx, msgs, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("== 不流式：%v 后一次拿到 %d 个字\n\n", time.Since(start).Round(time.Millisecond), len([]rune(ans.Content)))

	start = time.Now()
	var first time.Duration
	n := 0
	ans, usage, err := c.ChatStream(ctx, msgs, nil, func(delta string) {
		if n == 0 {
			first = time.Since(start)
		}
		n++
		fmt.Print(delta) // 一段一段打出来，就是页面上"打字"的效果
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\n\n== 流式：%v 看到第一个字，%v 全部收完，共 %d 块、%d 个字（生成 %d token）\n",
		first.Round(time.Millisecond), time.Since(start).Round(time.Millisecond), n, len([]rune(ans.Content)), usage.CompletionTokens)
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
