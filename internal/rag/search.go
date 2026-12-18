package rag

import (
	"context"
	"regexp"
	"sort"
)

// Keyword 关键字检索（第 7 章）：问题用 IK 切成词，在 text 的倒排索引里找，按 BM25 打分。
// BM25 粗略说：问题里的词在这块里出现得越多、这个词在别的块里越少见（越"专"），分越高；块越长，分摊得越低。
func (s *Store) Keyword(ctx context.Context, query string, k int) ([]Hit, int, error) {
	q := map[string]any{
		"size":    k,
		"query":   map[string]any{"match": map[string]any{"text": query}},
		"_source": []string{"doc", "chapter", "article", "text"},
	}
	return s.search(ctx, q)
}

// ByArticle 条号精确匹配：问题里写了"第二十条"，就直接按 article 字段取（term 查询，不分词、不打分）。
// 条号是结构化的字段，能精确对上的就别让打分去猜。
func (s *Store) ByArticle(ctx context.Context, article string) ([]Hit, int, error) {
	q := map[string]any{
		"size":    5,
		"query":   map[string]any{"term": map[string]any{"article": article}},
		"_source": []string{"doc", "chapter", "article", "text"},
	}
	return s.search(ctx, q)
}

var articleInQuery = regexp.MustCompile(`第[一二三四五六七八九十百]+条`)

// rrfK 是 RRF 公式里的常数 60（论文和 ES 的默认值）：让第 1 名和第 2 名的差距不至于太大，名次靠后的也有一点分。
const rrfK = 60

// RRF 倒数排名融合：几路结果只看名次、不看分数，每路给 1/(60 + 名次)，同一块在几路里的分加起来。
// 为什么不直接把分数加起来：BM25 的分没有上限（这里常见 2～15），向量的分在 0～1，量纲不同，直接加等于只看 BM25。
// 返回的 Score 是 RRF 分；Ranks 记下这块在每一路里排第几（日志和实验里看）。
func RRF(lists ...[]Hit) []Fused {
	byID := map[string]*Fused{}
	for route, list := range lists {
		for rank, h := range list {
			f, ok := byID[h.ID]
			if !ok {
				f = &Fused{Hit: h, Ranks: make([]int, len(lists))}
				f.Hit.Score = 0
				byID[h.ID] = f
			}
			f.Score += 1.0 / float64(rrfK+rank+1) // rank 从 0 开始，名次 = rank+1
			f.Ranks[route] = rank + 1
		}
	}
	out := make([]Fused, 0, len(byID))
	for _, f := range byID {
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].ID < out[j].ID // 分数一样时按 ID 排，结果稳定
	})
	return out
}

// Fused 合并后的一块：Ranks[i] 是它在第 i 路里的名次，0 表示那一路没找到它。
type Fused struct {
	Hit
	Ranks []int `json:"ranks"`
}

// Retriever 混合检索：关键字一路 + 向量一路（问题里写了条号再加一路精确匹配），RRF 合并，取前 n 块（第 7 章）。
type Retriever struct {
	store *Store
	emb   *Embedder
	each  int // 每一路先取多少块再合并（比最后要的多一些，合并时才有得挑）
}

func NewRetriever(store *Store, emb *Embedder) *Retriever {
	return &Retriever{store: store, emb: emb, each: 10}
}

// Search 两路并发：关键字检索不用等向量化，先发出去；向量化回来后再做 kNN。
// 一路出错时用另一路的结果，两路都错才报错。
func (r *Retriever) Search(ctx context.Context, query string, n int) ([]Fused, error) {
	type res struct {
		hits []Hit
		err  error
	}
	kwCh := make(chan res, 1) // 带 1 个缓冲：下面提前返回时，goroutine 也能写完退出，不会卡住
	go func() {
		hits, _, err := r.store.Keyword(ctx, query, r.each)
		kwCh <- res{hits, err}
	}()

	var vecHits []Hit
	vec, vecErr := r.emb.Embed(ctx, query)
	if vecErr == nil {
		vecHits, _, vecErr = r.store.KNN(ctx, vec, r.each, r.each*10)
	}
	kw := <-kwCh
	if kw.err != nil && vecErr != nil {
		return nil, kw.err
	}
	var exact []Hit
	if a := articleInQuery.FindString(query); a != "" {
		exact, _, _ = r.store.ByArticle(ctx, a) // 出错就当没有这一路
	}
	fused := RRF(kw.hits, vecHits, exact) // 出错或没有的那一路是 nil，等于只用其他几路
	if len(fused) > n {
		fused = fused[:n]
	}
	return fused, nil
}
