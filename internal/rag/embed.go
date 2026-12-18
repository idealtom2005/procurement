package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// Embedder 把一段文字变成一串数字（向量）（第 5 章）。用的是火山方舟的豆包向量模型。
// 建索引时每块调一次，提问时问题再调一次：两边必须用同一个模型、同样的维度，数字才能放在一起比。
type Embedder struct {
	baseURL, apiKey, model string
	dims                   int // 向量有多少个数；模型支持 1024 / 2048，越长越细，但占的空间和计算也越多
	http                   *http.Client
}

func NewEmbedder(baseURL, apiKey, model string, dims int) *Embedder {
	return &Embedder{baseURL: baseURL, apiKey: apiKey, model: model, dims: dims, http: &http.Client{Timeout: 30 * time.Second}}
}

func (e *Embedder) Dims() int { return e.dims }

// Embed 一段文字 → 一个向量。
// 多模态模型（名字带 vision）走 /embeddings/multimodal，一次请求只出一个向量；
// 纯文本模型走 OpenAI 兼容的 /embeddings，input 可以一次放多段（这里只放一段，统一成一样的用法）。
func (e *Embedder) Embed(ctx context.Context, text string) ([]float32, error) {
	multimodal := strings.Contains(e.model, "vision")
	body := map[string]any{"model": e.model, "dimensions": e.dims}
	path := "/embeddings"
	if multimodal {
		path = "/embeddings/multimodal"
		body["input"] = []map[string]string{{"type": "text", "text": text}}
	} else {
		body["input"] = []string{text}
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", e.baseURL+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.apiKey)
	resp, err := e.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("向量模型返回 %d: %s", resp.StatusCode, raw)
	}
	type item struct {
		Embedding []float32 `json:"embedding"`
	}
	if multimodal { // {"data": {"embedding": [...]}}
		var out struct{ Data item }
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		return out.Data.Embedding, nil
	}
	var out struct{ Data []item } // {"data": [{"embedding": [...]}]}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Data) == 0 {
		return nil, fmt.Errorf("解析向量: %v", err)
	}
	return out.Data[0].Embedding, nil
}

// Cosine 余弦相似度：两个向量方向有多接近，1 最像，0 不相干。
// 豆包返回的向量长度都已经是 1（归一化过），这时余弦相似度就等于点积：对应位置相乘再加起来。
func Cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
