import { Button, InputNumber, message, Table } from 'antd'
import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { api, idemKey, success } from './api'
import { TINT, type Tint } from './theme'

// 小胶囊：浅底深字。颜色名沿用 types.ts 里状态表写的那几个，具体颜色在 styles.css 的 .pill-*
export function Pill({ color = 'default', dot, children }: { color?: string; dot?: boolean; children: ReactNode }) {
  return <span className={`pill pill-${color}`}>{dot && <i />}{children}</span>
}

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
export function ReceiveTable({ rows, showPR, onDone }: { rows: ReceiveRow[]; showPR?: boolean; onDone: () => void }) {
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
      success(`收货成功：${r.material_name} ${qty[k]}${r.unit ?? ''}`)
      onDone()
    } finally {
      setBusy('')
    }
  }
  return (
    <Table rowKey={key} size="small" pagination={false} dataSource={rows} locale={{ emptyText: '没有要收的货' }} columns={[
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
