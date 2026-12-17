// llmdemo：第 1 章的实验。看两件事：
//  1. 大模型不记得上一次说了什么，要我们把历史一起发过去；
//  2. system 里写的规矩会改变它的回答。
//
// 在 projects/procurement 下运行：go run ./cmd/llmdemo
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"procurement/internal/llm"
)

const system = "你是公司的采购助手。回答不超过两句话。你现在查不到任何公司数据，不知道的就说不知道，不许编。"

func main() {
	c := llm.New("https://api.deepseek.com", apiKey(), "deepseek-flash")

	first := []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "我想买 20 台显示器，预算 3 万。"},
	}
	answer := ask(c, "第一次", first)

	ask(c, "第二次，不带历史", []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "我刚才说要买几台？"},
	})

	ask(c, "第二次，带上历史", append(first, answer,
		llm.Message{Role: "user", Content: "我刚才说要买几台？"}))

	ask(c, "问公司数据", []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "公司上次买显示器多少钱一台？"},
	})
}

func ask(c *llm.Client, title string, messages []llm.Message) llm.Message {
	answer, usage, err := c.Chat(context.Background(), messages, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("== %s（发了 %d 条消息，%d token；生成 %d token）\n问：%s\n答：%s\n\n", title, len(messages),
		usage.PromptTokens, usage.CompletionTokens, messages[len(messages)-1].Content, answer.Content)
	return answer
}

// apiKey 先看环境变量，没有再从当前目录的 .env 里读。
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
