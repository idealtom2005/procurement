import { Button, InputNumber, message, Table, type TablePaginationConfig } from 'antd'
import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { api, idemKey, success } from './api'
import { TINT, type Tint } from './theme'

// 小胶囊：浅底深字。颜色名沿用 types.ts 里状态表写的那几个，具体颜色在 styles.css 的 .pill-*
export function Pill({ color = 'default', dot, children }: { color?: string; dot?: boolean; children: ReactNode }) {
  return <span className={`pill pill-${color}`}>{dot && <i />}{children}</span>
}

// 列表页一屏放得下几行：窗口高度减去固定占掉的部分，再除以行高。这几个数和 styles.css 的"列表页"那段一致。
// 浏览器缩放到 80% 时窗口能放的内容变多，行数就跟着变多，不会在底下留一大块空白
const LIST_CHROME = 246 // 顶栏、标题、分页和留白
const HEAD_ROW = 36
const ROW = 40
const rowsFit = (extra: number) => Math.min(100, Math.max(10, Math.floor((innerHeight - LIST_CHROME - extra - HEAD_ROW) / ROW)))

// 后端分页的列表共用：记住第几页、每页几条，props 直接给 Table 的 pagination。
// 每页条数默认按窗口高度来，窗口变了跟着变；用户自己选过就按他选的。extra 是表格上面还有别的内容（比如一行说明）占的高度。
// total 是后端返回的总条数；办完一条后最后一页空了（比如收完最后一行），自动退回前一页
export function usePaging(total: number | undefined, unit = '条', extra = 0) {
  const [{ page, size }, set] = useState(() => ({ page: 1, size: rowsFit(extra) }))
  const [fit, setFit] = useState(size)
  const [chosen, setChosen] = useState(false)
  const setPage = (p: number) => set((v) => ({ ...v, page: p }))
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>
    const f = () => { // 拖窗口时一秒触发几十次，停下来再算，免得一直发请求
      clearTimeout(timer)
      timer = setTimeout(() => setFit(rowsFit(extra)), 200)
    }
    addEventListener('resize', f)
    return () => { clearTimeout(timer); removeEventListener('resize', f) }
  }, [extra])
  useEffect(() => { // 行数变了：翻到原来第一行所在的那一页，不跳走
    if (!chosen) set((v) => (v.size === fit ? v : { page: Math.floor(((v.page - 1) * v.size) / fit) + 1, size: fit }))
  }, [fit, chosen])
  useEffect(() => {
    if (total !== undefined && page > 1 && (page - 1) * size >= total) setPage(Math.max(1, Math.ceil(total / size)))
  }, [total, page, size])
  return {
    page, size, setPage,
    props: {
      current: page, pageSize: size, total, showSizeChanger: (total ?? 0) > 10, showQuickJumper: (total ?? 0) > size,
      pageSizeOptions: [...new Set([fit, 10, 20, 50])].sort((a, b) => a - b), showTotal: (t: number) => `共 ${t} ${unit}`,
      onChange: (p: number, s: number) => {
        if (s === size) return setPage(p)
        setChosen(s !== fit)
        set({ page: 1, size: s }) // 改了每页条数就回到第 1 页
      },
    } satisfies TablePaginationConfig,
  }
}

// 一次取回来、条数不多的表：每页 10 条，不满一页就不显示分页
export const SHORT_PAGES: TablePaginationConfig = { pageSize: 10, hideOnSinglePage: true, showSizeChanger: false }

// 三单匹配的结果提示（开发票、重新匹配以后）。请求成功不等于匹配通过，有差异时要说出来
export const matchMessage = (inv: { match_status: number; match_note: string }, prefix = '') =>
  inv.match_status === 2 ? success(prefix + '三单匹配通过') : message.warning(`${prefix}三单匹配有差异${inv.match_note ? '：' + inv.match_note : ''}`, 5)

// 状态标签：传状态值和那张"值 → [文字, 颜色]"的表。进行中的（processing）圆点会一闪一闪
export function StatusTag({ map, value }: { map: Record<number, [string, string]>; value: number }) {
  const [text, color] = map[value] ?? [String(value), 'default']
  return <Pill color={color} dot>{text}</Pill>
}

// 彩色圆角小图标（iOS"设置"里的那种）
export function IconTile({ tint, size = 28, children }: { tint: Tint; size?: number; children: ReactNode }) {
  const [from, to] = TINT[tint]
  return (
    <span className="tile" style={{ width: size, height: size, borderRadius: size * 0.29, fontSize: size * 0.54, background: `linear-gradient(160deg, ${from}, ${to})` }}>
      {children}
    </span>
  )
}

// 数字从 0 滚到目标值。系统设置了"减少动态效果"就直接显示结果
export function CountUp({ value, digits = 0 }: { value: number; digits?: number }) {
  const [n, setN] = useState(0)
  useEffect(() => {
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) return setN(value)
    const start = performance.now()
    let id = requestAnimationFrame(function tick(now) {
      const t = Math.min(Math.max((now - start) / 900, 0), 1)
      setN(value * (1 - (1 - t) ** 4)) // 先快后慢
      if (t < 1) id = requestAnimationFrame(tick)
    })
    return () => cancelAnimationFrame(id)
  }, [value])
  return <>{n.toLocaleString('zh-CN', { minimumFractionDigits: digits, maximumFractionDigits: digits })}</>
}

// 收货表的一行：哪张申请的哪个物料，订了、发了、收了多少
export type ReceiveRow = {
  pr_id: number; pr_no?: string; title?: string; material_id: number; material_name: string; unit?: string
  quantity: number; shipped_qty: number; received_qty: number
}

// 按物料确认收货（6-1）：每个物料一行，显示 订购 / 已发 / 已收 / 待收（已发未收）/ 未发，
// "本次收"默认填待收数量，最多也只能收到待收数量；每行最右边一个"确认收货"，只收这一行。
// 调 POST /purchase-requests/:id/receipts（后端再分到对应的订单）。申请详情和"待我收货"两处共用。
export function ReceiveTable({ rows, showPR, onDone, pagination = false }: {
  rows: ReceiveRow[]; showPR?: boolean; onDone: () => void; pagination?: TablePaginationConfig | false
}) {
  const key = (r: ReceiveRow) => `${r.pr_id}-${r.material_id}`
  const [qty, setQty] = useState<Record<string, number>>(() =>
    Object.fromEntries(rows.map((r) => [key(r), r.shipped_qty - r.received_qty])))
  const [busy, setBusy] = useState('')
  const [idem] = useState(() => new Map<string, string>()) // 每行一个幂等键：连点、网络重试只收一次
  const receive = async (r: ReceiveRow) => {
    const k = key(r)
    if (!idem.has(k)) idem.set(k, idemKey())
    setBusy(k)
    try {
      await api('POST', `/purchase-requests/${r.pr_id}/receipts`, { items: [{ material_id: r.material_id, quantity: qty[k] }] },
        { 'Idempotency-Key': idem.get(k)! })
      const all = r.received_qty + qty[k] >= r.quantity
      success(`收货成功：${r.material_name} ${qty[k]}${r.unit ?? ''}${all ? '，已收齐。下一步等供应商开发票' : ''}`)
      onDone()
    } finally {
      setBusy('')
    }
  }
  return (
    <Table rowKey={key} size="small" pagination={pagination} dataSource={rows} locale={{ emptyText: '没有要收的货' }} columns={[
      ...(showPR ? [{ title: '申请', dataIndex: 'title', render: (v: string, r: ReceiveRow) => <Link to={`/purchase-requests/${r.pr_id}`}>{v || r.pr_no}</Link> }] : []),
      { title: '物料', dataIndex: 'material_name' },
      { title: '订购', dataIndex: 'quantity', align: 'right' as const, render: (v: number, r: ReceiveRow) => `${v}${r.unit ?? ''}` },
      { title: '供应商已发', dataIndex: 'shipped_qty', align: 'right' as const },
      { title: '已收', dataIndex: 'received_qty', align: 'right' as const },
      { title: '待收（已发未收）', align: 'right' as const, render: (_: unknown, r: ReceiveRow) => {
        const n = r.shipped_qty - r.received_qty
        return n > 0 ? <Pill color="orange">{n}</Pill> : 0
      } },
      { title: '还没发', align: 'right' as const, render: (_: unknown, r: ReceiveRow) => r.quantity - r.shipped_qty },
      { title: '本次收', render: (_: unknown, r: ReceiveRow) => {
        const max = r.shipped_qty - r.received_qty
        return max > 0
          ? <InputNumber size="small" min={1} max={max} value={qty[key(r)]} onChange={(v) => setQty({ ...qty, [key(r)]: v ?? 0 })} />
          : <span style={{ color: '#999' }}>{r.received_qty >= r.quantity ? '已收齐' : '等供应商发货'}</span>
      } },
      { title: '', className: 'act', align: 'right' as const, render: (_: unknown, r: ReceiveRow) => (r.shipped_qty > r.received_qty
        ? <Button size="small" type="primary" disabled={!(qty[key(r)] > 0)} loading={busy === key(r)} onClick={() => receive(r)}>确认收货</Button>
        : null) },
    ]} />
  )
}
