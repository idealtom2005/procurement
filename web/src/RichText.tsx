// 助手的回答是 Markdown（**加粗**、- 列表、表格）。这里只认模型常用的几种，直接拼成 React 元素：
// 不经过 innerHTML，所以回答里就算带了 <script> 也只会当普通文字显示。
import type { ReactNode } from 'react'

const inline = (s: string): ReactNode[] =>
  s.split(/(\*\*[^*]+\*\*|`[^`]+`)/).map((p, i) =>
    p.length > 4 && p.startsWith('**') && p.endsWith('**') ? <b key={i}>{p.slice(2, -2)}</b> : p.length > 2 && p.startsWith('`') && p.endsWith('`') ? <code key={i}>{p.slice(1, -1)}</code> : p,
  )

const cells = (row: string) => row.trim().replace(/^\||\|$/g, '').split('|').map((c) => c.trim())
const UL = /^\s*[-*•]\s+/
const OL = /^\s*\d+[.、)]\s+/
const isRule = (s?: string) => !!s && /^\s*\|?[\s:|-]*-[\s:|-]*$/.test(s) && s.includes('|') // 表头下面那行 |---|---|

export default function RichText({ text }: { text: string }) {
  const lines = text.split('\n')
  const out: ReactNode[] = []
  for (let i = 0; i < lines.length; ) {
    const line = lines[i]
    const key = i
    if (!line.trim()) {
      i++
    } else if (line.includes('|') && isRule(lines[i + 1])) {
      const head = cells(line)
      const rows: string[][] = []
      for (i += 2; i < lines.length && lines[i].includes('|'); i++) rows.push(cells(lines[i]))
      out.push(
        <div className="rt-table" key={key}>
          <table>
            <thead><tr>{head.map((c, j) => <th key={j}>{inline(c)}</th>)}</tr></thead>
            <tbody>{rows.map((r, j) => <tr key={j}>{r.map((c, k) => <td key={k}>{inline(c)}</td>)}</tr>)}</tbody>
          </table>
        </div>,
      )
    } else if (UL.test(line) || OL.test(line)) {
      const re = UL.test(line) ? UL : OL
      const start = re === OL ? parseInt(line.trim(), 10) : undefined
      const items: string[] = []
      for (; i < lines.length && re.test(lines[i]); i++) items.push(lines[i].replace(re, ''))
      const lis = items.map((t, j) => <li key={j}>{inline(t)}</li>)
      out.push(re === UL ? <ul key={key}>{lis}</ul> : <ol key={key} start={start}>{lis}</ol>)
    } else if (/^#{1,6}\s/.test(line)) {
      out.push(<p className="rt-h" key={key}>{inline(line.replace(/^#+\s+/, ''))}</p>)
      i++
    } else {
      out.push(<p key={key}>{inline(line)}</p>)
      i++
    }
  }
  return <div className="rt">{out}</div>
}
