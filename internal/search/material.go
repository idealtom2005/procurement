// Package search 是 4-9 加的物料搜索：MySQL 是数据的"正本"，ES 里放一份专门用来搜的"副本"。
//
// ES 对外是 HTTP + JSON 接口，这里直接用 net/http 调，能看清每一步发给 ES 的是什么：
//
//	建索引       PUT    /material              （带 mapping：每个字段怎么存、怎么切词）
//	写一条       PUT    /material/_doc/<id>    （有就覆盖，没有就新建）
//	删一条       DELETE /material/_doc/<id>
//	批量写       POST   /_bulk
//	搜           POST   /material/_search
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"procurement/internal/model"
)

// mapping 建索引时告诉 ES：有哪些字段、每个字段是什么类型、怎么切词（相当于 MySQL 的建表语句）。
//   - text：要切词、进倒排索引，能"搜"（名称、规格）
//   - keyword：不切词，整个值当一个词，只能"等于"（编码、分类、单位）
//   - analyzer：写进 ES 时怎么切 —— ik_max_word 切得细，多存几个词
//   - search_analyzer：搜的时候怎么切 —— ik_smart 切得粗，再加同义词
//
// 一个分词器（analyzer）是三步流水线：char_filter 先改原文 → tokenizer 切成词 → filter 再改每个词。
// ik_smart 会把"27寸"合成一个词，索引里却是"27"和"寸"两个词，所以先用 digit_space 在数字和汉字中间插个空格。
//
// 同义词表现在写在这里；真实项目里由采购员维护，放成 ES 节点上的文件或用同义词 API 更新。
const mapping = `{
  "settings": {
    "number_of_shards": 1,
    "number_of_replicas": 0,
    "analysis": {
      "char_filter": {
        "digit_space": { "type": "pattern_replace", "pattern": "([0-9])([\u4e00-\u9fa5])", "replacement": "$1 $2" }
      },
      "filter": {
        "material_synonym": {
          "type": "synonym_graph",
          "synonyms": [
            "显示器, 显示屏, 屏幕",
            "中性笔, 签字笔, 水笔",
            "打印纸, 复印纸",
            "办公椅, 椅子, 转椅"
          ]
        }
      },
      "analyzer": {
        "ik_smart_synonym": {
          "char_filter": ["digit_space"],
          "tokenizer": "ik_smart",
          "filter": ["lowercase", "material_synonym"]
        }
      }
    }
  },
  "mappings": {
    "properties": {
      "id":        { "type": "long" },
      "code":      { "type": "keyword" },
      "name":      { "type": "text", "analyzer": "ik_max_word", "search_analyzer": "ik_smart_synonym" },
      "spec":      { "type": "text", "analyzer": "ik_max_word", "search_analyzer": "ik_smart_synonym" },
      "unit":      { "type": "keyword" },
      "category":  { "type": "keyword" },
      "ref_price": { "type": "scaled_float", "scaling_factor": 100 },
      "status":    { "type": "byte" }
    }
  }
}`

// Client 连一个 ES 索引。
type Client struct {
	base  string // http://127.0.0.1:9200
	index string // material
	hc    *http.Client
}

func New(addr, index string) *Client {
	// 超时设短：ES 慢了、挂了，搜索要快速失败、退回 MySQL（见 service.MaterialService）
	return &Client{base: strings.TrimRight(addr, "/"), index: index, hc: &http.Client{Timeout: 2 * time.Second}}
}

// SetTimeout 改每个请求的超时。全量导入一批几千条要好几秒，用长一些的超时。
func (c *Client) SetTimeout(d time.Duration) { c.hc.Timeout = d }

// doc 是存进 ES 的一条物料（ES 里叫"文档"）。价格存成数字，方便以后按价格过滤、排序。
type doc struct {
	ID       uint64  `json:"id"`
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Spec     string  `json:"spec"`
	Unit     string  `json:"unit"`
	Category string  `json:"category"`
	RefPrice float64 `json:"ref_price"`
	Status   int8    `json:"status"`
}

func toDoc(m model.Material) doc {
	return doc{ID: m.ID, Code: m.Code, Name: m.Name, Spec: m.Spec, Unit: m.Unit,
		Category: m.Category, RefPrice: m.RefPrice.InexactFloat64(), Status: m.Status}
}

// EnsureIndex 索引不存在就按 mapping 建。已经有了不动它（mapping 建好后字段类型不能改，要改只能建新索引再导一遍）。
func (c *Client) EnsureIndex(ctx context.Context) error {
	st, _, err := c.do(ctx, "HEAD", "/"+c.index, nil)
	if err != nil {
		return err
	}
	if st == 200 {
		return nil
	}
	return c.must(c.do(ctx, "PUT", "/"+c.index, []byte(mapping)))
}

// Count 返回索引里有多少条；索引不存在返回 0（4-10：一键启动时判断要不要全量导入）。
func (c *Client) Count(ctx context.Context) (int64, error) {
	st, body, err := c.do(ctx, "GET", "/"+c.index+"/_count", nil)
	if err != nil {
		return 0, err
	}
	if st == 404 {
		return 0, nil
	}
	if err := c.must(st, body, nil); err != nil {
		return 0, err
	}
	var r struct {
		Count int64 `json:"count"`
	}
	err = json.Unmarshal(body, &r)
	return r.Count, err
}

// DropIndex 删掉整个索引（重建时用）。
func (c *Client) DropIndex(ctx context.Context) error {
	st, body, err := c.do(ctx, "DELETE", "/"+c.index, nil)
	if err != nil || st == 404 {
		return err
	}
	return c.must(st, body, nil)
}

// Upsert 写一条：同一个 id 写两次，第二次覆盖第一次，所以重复消费没关系（幂等）。
func (c *Client) Upsert(ctx context.Context, m model.Material) error {
	b, _ := json.Marshal(toDoc(m))
	return c.must(c.do(ctx, "PUT", fmt.Sprintf("/%s/_doc/%d", c.index, m.ID), b))
}

// Delete 删一条。本来就没有（404）也算成功。
func (c *Client) Delete(ctx context.Context, id uint64) error {
	st, body, err := c.do(ctx, "DELETE", fmt.Sprintf("/%s/_doc/%d", c.index, id), nil)
	if err != nil || st == 404 {
		return err
	}
	return c.must(st, body, nil)
}

// Bulk 一次请求写很多条（全量导入用）。格式是每条两行：一行动作、一行内容。
func (c *Client) Bulk(ctx context.Context, list []model.Material) error {
	var buf bytes.Buffer
	for _, m := range list {
		fmt.Fprintf(&buf, `{"index":{"_index":%q,"_id":"%d"}}`+"\n", c.index, m.ID)
		b, _ := json.Marshal(toDoc(m))
		buf.Write(b)
		buf.WriteByte('\n')
	}
	st, body, err := c.do(ctx, "POST", "/_bulk", buf.Bytes())
	if err := c.must(st, body, err); err != nil {
		return err
	}
	var r struct {
		Errors bool `json:"errors"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	if r.Errors {
		return fmt.Errorf("bulk 有失败的条目: %.300s", body)
	}
	return nil
}

// Refresh 让刚写进去的马上能搜到。ES 默认每 1 秒才把新写的数据变成可搜索（近实时），实验里要立刻查才调它。
func (c *Client) Refresh(ctx context.Context) error {
	return c.must(c.do(ctx, "POST", "/"+c.index+"/_refresh", nil))
}

// Search 按关键字搜启用的物料，按相关度从高到低，返回这一页和总条数。
//   - multi_match 在 name、spec 两个字段里一起找；name^3 表示名称里命中的分数乘 3（名称比规格重要）
//   - cross_fields：把两个字段当成一个大字段，"戴尔 27 寸显示器 4K" 的词有的在名称、有的在规格，也能凑齐
//   - operator and：切出来的每个词都要命中（同义词算命中），"显示器 27寸" 不会把 24 寸的也搜出来
//   - filter 里的条件只过滤、不算分（只要启用的）
func (c *Client) Search(ctx context.Context, q string, page, size int) ([]model.Material, int64, error) {
	query := map[string]any{
		"from":             (page - 1) * size,
		"size":             size,
		"track_total_hits": true, // 默认总数超过 1 万只返回"至少 1 万"，这里要精确的数
		"query": map[string]any{
			"bool": map[string]any{
				"must": map[string]any{
					"multi_match": map[string]any{
						"query":    q,
						"fields":   []string{"name^3", "spec"},
						"type":     "cross_fields",
						"operator": "and",
					},
				},
				"filter": map[string]any{"term": map[string]any{"status": 1}},
			},
		},
	}
	b, _ := json.Marshal(query)
	st, body, err := c.do(ctx, "POST", "/"+c.index+"/_search", b)
	if err := c.must(st, body, err); err != nil {
		return nil, 0, err
	}
	var r struct {
		Hits struct {
			Total struct {
				Value int64 `json:"value"`
			} `json:"total"`
			Hits []struct {
				Source doc `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, 0, err
	}
	list := make([]model.Material, 0, len(r.Hits.Hits))
	for _, h := range r.Hits.Hits {
		d := h.Source
		m := model.Material{ID: d.ID, Code: d.Code, Name: d.Name, Spec: d.Spec, Unit: d.Unit, Category: d.Category, Status: d.Status}
		m.RefPrice = decimal.NewFromFloat(d.RefPrice).Round(2)
		list = append(list, m)
	}
	return list, r.Hits.Total.Value, nil
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	ct := "application/json"
	if path == "/_bulk" {
		ct = "application/x-ndjson" // bulk 是一行一个 JSON
	}
	req.Header.Set("Content-Type", ct)
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("es %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

// must 把"不是 2xx"也当成错误。
func (c *Client) must(st int, body []byte, err error) error {
	if err != nil {
		return err
	}
	if st < 200 || st >= 300 {
		return fmt.Errorf("es 返回 %d: %.300s", st, body)
	}
	return nil
}
