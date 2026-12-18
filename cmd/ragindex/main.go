// ragindex：6-3 离线建索引。读制度文档 → 按条切 → 每块向量化 → 写进 ES 的 policy_chunk 索引。
// 制度改了就重跑一次。在 projects/procurement 下运行（宿主机连 127.0.0.1:9200）：
//
//	go run ./cmd/ragindex
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"procurement/internal/config"
	"procurement/internal/rag"
)

func main() {
	loadDotEnv() // EMBED_API_KEY、EMBED_MODEL 在 .env 里
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatal(err)
	}
	if cfg.RAG.EmbedAPIKey == "" {
		log.Fatal("没有 EMBED_API_KEY：写进 projects/procurement/.env")
	}
	md, err := os.ReadFile(cfg.RAG.PolicyFile)
	if err != nil {
		log.Fatal(err)
	}
	t0 := time.Now()
	emb := rag.NewEmbedder(cfg.RAG.EmbedBaseURL, cfg.RAG.EmbedAPIKey, cfg.RAG.EmbedModel, cfg.RAG.Dims)
	store := rag.NewStore(cfg.ES.Addr, cfg.RAG.Index, cfg.RAG.Dims)
	n, err := rag.Build(context.Background(), store, emb, string(md), cfg.RAG.MaxRunes)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("写入 %s：%d 块，用时 %.1fs\n", cfg.RAG.Index, n, time.Since(t0).Seconds())
}

// loadDotEnv 把 .env 里还没设的变量设上（只认 KEY=VALUE 行）。
func loadDotEnv() {
	data, _ := os.ReadFile(".env")
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && !strings.HasPrefix(k, "#") && os.Getenv(k) == "" {
			os.Setenv(k, strings.TrimSpace(v))
		}
	}
}
