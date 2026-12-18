package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// mapping 制度块的索引（第 6 章）。和 4-9 的物料索引一样是"建表语句"，多了一个向量字段：
//   - text：原文，用 IK 分词进倒排索引，第 7 章的关键字搜用它
//   - vector：dense_vector，1024 个数；index: true 表示给它建 HNSW 图，才能用 kNN 快速找最近的
//   - similarity: cosine 表示按余弦相似度比；ES 返回的分数是 (1 + 余弦) / 2，落在 0～1
//   - index_options.type: hnsw 存原始的 float；ES 8.15 默认是 int8_hnsw（每个数压成 1 字节，省 3/4 内存，精度略降）
//   - doc / chapter / article：keyword，不分词，用来过滤（比如只搜某一份制度）和拼出处
const mapping = `{
  "settings": { "number_of_shards": 1, "number_of_replicas": 0 },
  "mappings": {
    "properties": {
      "doc":     { "type": "keyword" },
      "chapter": { "type": "keyword" },
      "article": { "type": "keyword" },
      "text":    { "type": "text", "analyzer": "ik_max_word", "search_analyzer": "ik_smart" },
      "vector":  { "type": "dense_vector", "dims": %d, "index": true, "similarity": "cosine",
                   "index_options": { "type": "hnsw", "m": 16, "ef_construction": 100 } }
    }
  }
}`

// Store 制度块在 ES 里的索引。
type Store struct {
	base, index string
	dims        int
	hc          *http.Client
}

func NewStore(addr, index string, dims int) *Store {
	return &Store{base: strings.TrimRight(addr, "/"), index: index, dims: dims, hc: &http.Client{Timeout: 10 * time.Second}}
}

// Hit 检索结果：一块 + 分数。
type Hit struct {
	Chunk
	Score float64 `json:"score"`
}

// Recreate 删掉旧索引、按 mapping 新建。制度只有几十块，重建只要几秒，直接删了重来最简单；
// 线上要不停服务，做法是建一个新名字的索引、导完再把别名切过去（见笔记）。
func (s *Store) Recreate(ctx context.Context) error {
	if _, _, err := s.do(ctx, "DELETE", "/"+s.index, nil); err != nil {
		return err
	}
	return s.ok(s.do(ctx, "PUT", "/"+s.index, []byte(fmt.Sprintf(mapping, s.dims))))
}

// Bulk 一次写入多块：_bulk 的格式是两行一组，第一行"写到哪个 ID"，第二行是内容。
// refresh=true：写完立刻能搜到（默认要等最多 1 秒）。
func (s *Store) Bulk(ctx context.Context, chunks []Chunk, vecs [][]float32) error {
	var b bytes.Buffer
	for i, c := range chunks {
		meta, _ := json.Marshal(map[string]any{"index": map[string]string{"_index": s.index, "_id": c.ID}})
		body, _ := json.Marshal(map[string]any{"doc": c.Doc, "chapter": c.Chapter, "article": c.Article, "text": c.Text, "vector": vecs[i]})
		b.Write(meta)
		b.WriteByte('\n')
		b.Write(body)
		b.WriteByte('\n')
	}
	st, raw, err := s.do(ctx, "POST", "/_bulk?refresh=true", b.Bytes())
	if err != nil {
		return err
	}
	var out struct{ Errors bool }
	if st != 200 || json.Unmarshal(raw, &out) != nil || out.Errors {
		return fmt.Errorf("ES 批量写入失败 %d: %.300s", st, raw)
	}
	return nil
}

// KNN 向量检索（第 6 章）：找和问题向量最近的 k 块。
// num_candidates：HNSW 在图上先找这么多个候选，再从里面挑最好的 k 个。越大越准、越慢。
// 第二个返回值是 ES 自己算的耗时（毫秒，不含网络往返和 JSON 编解码）。
func (s *Store) KNN(ctx context.Context, vec []float32, k, numCandidates int) ([]Hit, int, error) {
	q := map[string]any{
		"knn":     map[string]any{"field": "vector", "query_vector": vec, "k": k, "num_candidates": numCandidates},
		"size":    k,
		"_source": []string{"doc", "chapter", "article", "text"}, // 向量 1024 个数，不用返回
	}
	return s.search(ctx, q)
}

func (s *Store) search(ctx context.Context, q any) ([]Hit, int, error) {
	body, _ := json.Marshal(q)
	st, raw, err := s.do(ctx, "POST", "/"+s.index+"/_search", body)
	if err != nil {
		return nil, 0, err
	}
	if st != 200 {
		return nil, 0, fmt.Errorf("ES 搜索失败 %d: %.300s", st, raw)
	}
	var out struct {
		Took int // ES 内部耗时，毫秒
		Hits struct {
			Hits []struct {
				ID     string  `json:"_id"`
				Score  float64 `json:"_score"`
				Source Chunk   `json:"_source"`
			}
		}
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, 0, err
	}
	hits := make([]Hit, len(out.Hits.Hits))
	for i, h := range out.Hits.Hits {
		h.Source.ID = h.ID
		hits[i] = Hit{Chunk: h.Source, Score: h.Score}
	}
	return hits, out.Took, nil
}

// Get 按 ID 取一块（实验里看存进去的样子）。ID 里有 # 和中文，要转义。
func (s *Store) Get(ctx context.Context, id string) ([]byte, error) {
	_, raw, err := s.do(ctx, "GET", "/"+s.index+"/_doc/"+url.PathEscape(id), nil)
	return raw, err
}

func (s *Store) do(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	ct := "application/json"
	if strings.HasPrefix(path, "/_bulk") {
		ct = "application/x-ndjson"
	}
	req.Header.Set("Content-Type", ct)
	resp, err := s.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

func (s *Store) ok(st int, raw []byte, err error) error {
	if err != nil {
		return err
	}
	if st >= 300 {
		return fmt.Errorf("ES 返回 %d: %.300s", st, raw)
	}
	return nil
}

// Build 离线建索引的整条线（第 6 章）：切分 → 每块向量化 → 删掉旧索引重建 → 批量写入。返回写了几块。
func Build(ctx context.Context, store *Store, emb *Embedder, markdown string, maxRunes int) (int, error) {
	chunks := Split(markdown, maxRunes)
	vecs := make([][]float32, len(chunks))
	for i, c := range chunks {
		v, err := emb.Embed(ctx, c.Text)
		if err != nil {
			return 0, fmt.Errorf("向量化 %s: %w", c.ID, err)
		}
		vecs[i] = v
	}
	// 先把向量都算完再动 ES：向量模型出错时旧索引还在，搜索照常
	if err := store.Recreate(ctx); err != nil {
		return 0, err
	}
	return len(chunks), store.Bulk(ctx, chunks, vecs)
}

// Exact 精确检索（第 6 章的对照组）：不用 HNSW 图，ES 把每一块都和问题算一遍余弦相似度再排序。
// 结果一定是真正最近的 k 个，但块越多越慢。线上不用，实验里拿来量 kNN 准不准、快多少。
func (s *Store) Exact(ctx context.Context, vec []float32, k int) ([]Hit, int, error) {
	q := map[string]any{
		"size": k,
		"query": map[string]any{"script_score": map[string]any{
			"query":  map[string]any{"match_all": map[string]any{}},
			"script": map[string]any{"source": "(cosineSimilarity(params.q, 'vector') + 1.0) / 2", "params": map[string]any{"q": vec}},
		}},
		"_source": []string{"doc", "chapter", "article", "text"},
	}
	return s.search(ctx, q)
}

// Delete 删掉整个索引（实验用完清理）。
func (s *Store) Delete(ctx context.Context) error {
	_, _, err := s.do(ctx, "DELETE", "/"+s.index, nil)
	return err
}
