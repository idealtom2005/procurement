// Package rag 是采购制度问答（6-3 第 4–8 章）：把制度切块、向量化、存进 ES，提问时混合检索出最相关的几块。
package rag

import (
	"fmt"
	"regexp"
	"strings"
)

// Chunk 是检索的最小单位：一块原文 + 出处。检索出来的是它，塞给模型的也是它。
type Chunk struct {
	ID      string `json:"id"`      // 文档名#条号#第几块，重建索引时同一块覆盖写，不会重复
	Doc     string `json:"doc"`     // 采购管理制度
	Chapter string `json:"chapter"` // 第三章 审批权限
	Article string `json:"article"` // 第十条
	Text    string `json:"text"`    // 拿去向量化、检索、给模型看的文字（开头带上章名和条号）
}

// Source 出处，回答时附上，用户可以去原文核对。
func (c Chunk) Source() string { return fmt.Sprintf("《%s》%s", c.Doc, c.Article) }

var articleRe = regexp.MustCompile(`^(第[一二三四五六七八九十百]+条)\s`)

// Split 按制度的结构切（第 4 章）：一条一块；一条太长（超过 maxRunes 字）就按行打包成几块，
// 后一块开头重复前一块的最后一行（重叠），免得一句话的前因后果被切在两边。
// 每块开头加上"章名 条号"：单看"（三）总额超过 5 万元的……"不知道在说审批，加上"第三章 审批权限 第十条"就知道了。
func Split(markdown string, maxRunes int) []Chunk {
	var (
		doc, chapter, article string
		lines                 []string // 当前这一条的各行
		out                   []Chunk
	)
	flush := func() {
		if article == "" {
			return
		}
		for i, body := range pack(lines, maxRunes) {
			out = append(out, Chunk{
				ID:  fmt.Sprintf("%s#%s#%d", doc, article, i+1),
				Doc: doc, Chapter: chapter, Article: article,
				Text: chapter + " " + body,
			})
		}
		article, lines = "", nil
	}
	for _, line := range strings.Split(markdown, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, ">"): // 空行、文档说明
		case strings.HasPrefix(line, "# "):
			doc = strings.TrimPrefix(line, "# ")
		case strings.HasPrefix(line, "## "):
			flush()
			chapter = strings.TrimPrefix(line, "## ")
		case articleRe.MatchString(line):
			flush()
			article = articleRe.FindStringSubmatch(line)[1]
			lines = []string{line}
		case article != "":
			lines = append(lines, line) // 条里的（一）（二）……
		}
	}
	flush()
	return out
}

// pack 把一条的各行装进不超过 maxRunes 字的块；装不下就开新块，新块先放上一块的最后一行（重叠）。
// 不够切的时候整行放（一行本身超长也不从中间截断），宁可某块稍长，也不切断一句话。
func pack(lines []string, maxRunes int) []string {
	var (
		blocks []string
		cur    []string
		n      int
	)
	for _, l := range lines {
		ln := len([]rune(l))
		if n+ln > maxRunes && len(cur) > 0 {
			blocks = append(blocks, strings.Join(cur, "\n"))
			last := cur[len(cur)-1]
			cur, n = []string{last}, len([]rune(last)) // 重叠：上一块的最后一行
			if lines[0] != last {
				// 续块开头补上条号，模型和检索都知道这是哪一条的后半段
				cur = append([]string{articleRe.FindStringSubmatch(lines[0])[1] + "（续）"}, cur...)
			}
		}
		cur = append(cur, l)
		n += ln
	}
	if len(cur) > 0 {
		blocks = append(blocks, strings.Join(cur, "\n"))
	}
	return blocks
}

// SplitFixed 对照组：不管结构，每 size 个字硬切一刀。第 4 章用来比较，线上不用。
func SplitFixed(text string, size int) []string {
	r := []rune(text)
	var out []string
	for i := 0; i < len(r); i += size {
		end := min(i+size, len(r))
		out = append(out, string(r[i:end]))
	}
	return out
}
