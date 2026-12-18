// memdemo：6-3 第 2 章的实验。同一段 9 轮对话，两种带历史的办法比一比：
//
//	全量：每轮把前面所有原文都带上
//	摘要：超过上限就把旧的压成摘要，只留最近 2 轮原文（memory.Compactor，和线上同一段代码，只是上限调小了）
//
// 看每轮发出去多少 token，最后问一句第 1 轮说过的事，看摘要有没有把它弄丢。
// 在 projects/procurement 下运行：go run ./cmd/memdemo
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"procurement/internal/llm"
	"procurement/internal/memory"
)

const system = "你是公司的采购助手，回答不超过三句话。"

var turns = []string{
	"我们研发部要扩招 20 个人，需要给新人配显示器，预算 3 万，月底前到货。",
	"显示器一般选多大尺寸合适？我们写代码为主。",
	"27 寸 2K 和 4K 差别大吗？",
	"那就 27 寸 2K 吧。IPS 和 VA 屏怎么选？",
	"要不要顺便配显示器支架？",
	"支架先不买。新人的键盘鼠标需要单独申请吗？",
	"好的。采购申请一般要写哪些内容？",
	"审批大概要几天？",
	"最后确认一下：我一开始说要买几台、预算多少、什么时候到货？",
}

func main() {
	c := llm.New("https://api.deepseek.com", apiKey(), "deepseek-flash")
	comp := memory.NewCompactor(c, 600, 2) // 线上是 6000 字、留 3 轮；这里调小，9 轮就能看到压缩
	ctx := context.Background()

	var full []llm.Message   // 全量：所有原文
	var recent []llm.Message // 摘要：最近的原文
	summary := ""            // 摘要：更早内容的摘要
	fmt.Println("轮  全量 token  摘要 token  说明")
	for i, q := range turns {
		u := llm.Message{Role: "user", Content: q}
		full = append(full, u)
		recent = append(recent, u)

		a1, us1 := ask(ctx, c, full)
		a2, us2 := ask(ctx, c, memory.Context(summary, recent))
		full = append(full, a1)
		recent = append(recent, a2)

		note := ""
		if cut := comp.Split(recent); cut >= 0 { // 和线上一样：每轮答完再看要不要压
			s, err := comp.Compact(ctx, summary, recent[:cut])
			if err != nil {
				log.Fatal(err)
			}
			note = fmt.Sprintf("压缩：%d 条原文 → 摘要 %d 字", cut, len([]rune(s)))
			summary, recent = s, recent[cut:]
		}
		fmt.Printf("%d  %10d  %10d  %s\n", i+1, us1.PromptTokens, us2.PromptTokens, note)
		if i == len(turns)-1 {
			fmt.Printf("\n全量的回答：%s\n摘要的回答：%s\n\n最后的摘要：\n%s\n", a1.Content, a2.Content, summary)
		}
	}
}

func ask(ctx context.Context, c *llm.Client, history []llm.Message) (llm.Message, llm.Usage) {
	msgs := append([]llm.Message{{Role: "system", Content: system}}, history...)
	ans, usage, err := c.Chat(ctx, msgs, nil)
	if err != nil {
		log.Fatal(err)
	}
	return ans, usage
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
