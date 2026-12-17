import { Button, InputNumber, Table, Tag } from 'antd'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api, idemKey } from './api'

// 状态标签：传状态值和那张"值 → [文字, 颜色]"的表
export function StatusTag({ map, value }: { map: Record<number, [string, string]>; value: number }) {
  const [text, color] = map[value] ?? [String(value), 'default']
  return <Tag color={color}>{text}</Tag>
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
        return n > 0 ? <Tag color="orange">{n}</Tag> : 0
      } },
      { title: '还没发', align: 'right' as const, render: (_: unknown, r: ReceiveRow) => r.quantity - r.shipped_qty },
      { title: '本次收', render: (_: unknown, r: ReceiveRow) => {
        const max = r.shipped_qty - r.received_qty
        return max > 0
          ? <InputNumber size="small" min={1} max={max} value={qty[key(r)]} onChange={(v) => setQty({ ...qty, [key(r)]: v ?? 0 })} />
          : <span style={{ color: '#999' }}>{r.received_qty >= r.quantity ? '已收齐' : '等供应商发货'}</span>
      } },
      { title: '', align: 'right' as const, render: (_: unknown, r: ReceiveRow) => (r.shipped_qty > r.received_qty
        ? <Button size="small" type="primary" disabled={!(qty[key(r)] > 0)} loading={busy === key(r)} onClick={() => receive(r)}>确认收货</Button>
        : null) },
    ]} />
  )
}
