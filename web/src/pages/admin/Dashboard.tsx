import { CheckCircleFilled, FileTextFilled, RightOutlined, SafetyCertificateFilled, WalletFilled } from '@ant-design/icons'
import { Card } from 'antd'
import { useEffect, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../../api'
import { CountUp, IconTile } from '../../components'
import type { Tint } from '../../theme'
import { LEVEL_NAME, PR_STATUS } from '../../types'

type KV = { k: string; n: number }
type D = { pr_count: number; pr_amount: string; approved_amount: string; pending_suppliers: number; status_counts: KV[]; daily: KV[]; backlog: KV[] }

const STATUS_COLOR: Record<string, string> = { '1': '#a3abbd', '2': '#0a6cff', '3': '#1fa463', '4': '#e5383b', '5': '#6b7488', '6': '#9a45dd' }
// 金额按大小换单位：不到 1 亿用"万元"，再大用"亿元"，不然卡片上是一长串数字
const bigMoney = (s: string) => (Number(s) >= 1e8 ? { value: Number(s) / 1e8, digits: 2, unit: '亿元' } : { value: Number(s) / 1e4, digits: 1, unit: '万元' })

// 管理员看板：一次请求 GET /admin/dashboard，后端对 MySQL 做几条 COUNT / SUM / GROUP BY 拼成一个结果。
export default function Dashboard() {
  const nav = useNavigate()
  const [d, setD] = useState<D>()
  const [drawn, setDrawn] = useState(false) // 折线只在第一次画的时候播动画，拉伸助手面板时不重播
  useEffect(() => {
    api<D>('GET', '/admin/dashboard').then(setD)
  }, [])
  if (!d) return <Card loading />

  const status = (d.status_counts ?? []).map((x) => ({ name: PR_STATUS[Number(x.k)]?.[0] ?? x.k, n: x.n, color: STATUS_COLOR[x.k] }))
  const backlog = [1, 2, 3].map((l) => ({ name: LEVEL_NAME[l], n: (d.backlog ?? []).find((x) => x.k === String(l))?.n ?? 0, color: '#f08c00' }))
  const daily = (d.daily ?? []).map((x) => ({ day: x.k.slice(5), n: x.n }))

  return (
    <div className="dash">
      <Stat tint="blue" icon={<FileTextFilled />} label="申请总数" value={d.pr_count} unit="张" />
      <Stat tint="indigo" icon={<WalletFilled />} label="申请总金额" note="不含撤回" {...bigMoney(d.pr_amount)} />
      <Stat tint="green" icon={<CheckCircleFilled />} label="已批准金额" {...bigMoney(d.approved_amount)} />
      <Stat tint="orange" icon={<SafetyCertificateFilled />} label="供应商准入待审核" value={d.pending_suppliers} unit="家" onClick={() => nav('/admin/supplier-review')} />

      <Card className="wide" title="近 30 天新建申请" size="small">
        <div className="chart"><ResponsiveContainer width="100%" height="100%">
          <AreaChart data={daily} margin={{ top: 8, right: 12, left: -12, bottom: 0 }}>
            <defs>
              <linearGradient id="wash" x1="0" y1="0" x2="0" y2="1">
                <stop offset="0" stopColor="#0a6cff" stopOpacity={0.24} />
                <stop offset="1" stopColor="#0a6cff" stopOpacity={0} />
              </linearGradient>
            </defs>
            <CartesianGrid vertical={false} stroke="#e6e8f0" />
            <XAxis dataKey="day" tickLine={false} axisLine={false} tick={{ fontSize: 12, fill: '#62656f' }} minTickGap={28} tickMargin={8} />
            <YAxis allowDecimals={false} tickLine={false} axisLine={false} tick={{ fontSize: 12, fill: '#62656f' }} />
            <Tooltip cursor={{ stroke: '#b9c0d0' }} content={({ active, payload, label }) => (active && payload?.length
              ? <div className="chart-tip"><span>{label}</span><b>{payload[0].value} 张</b></div> : null)} />
            <Area type="monotone" dataKey="n" stroke="#0a6cff" strokeWidth={2} fill="url(#wash)" activeDot={{ r: 5, stroke: '#fff', strokeWidth: 2 }}
              isAnimationActive={!drawn} animationDuration={1000} onAnimationEnd={() => setDrawn(true)} />
          </AreaChart>
        </ResponsiveContainer></div>
      </Card>
      <Card className="half" title="申请状态分布" size="small"><Bars rows={status} /></Card>
      <Card className="half" title="待审批积压" size="small"><Bars rows={backlog} /></Card>
    </div>
  )
}

function Stat({ tint, icon, label, note, value, digits, unit, onClick }: {
  tint: Tint; icon: ReactNode; label: string; note?: string; value: number; digits?: number; unit: string; onClick?: () => void
}) {
  const body = (
    <>
      <span className="stat-top"><IconTile tint={tint} size={40}>{icon}</IconTile>{onClick && <RightOutlined />}</span>
      <span className="stat-num"><CountUp value={value} digits={digits} /><small>{unit}</small></span>
      <span className="stat-label">{label}{note && <em>{note}</em>}</span>
    </>
  )
  return onClick ? <button className={`stat stat-${tint}`} onClick={onClick}>{body}</button> : <div className={`stat stat-${tint}`}>{body}</div>
}

// 横条图：名字、条、数值一行，数值直接写出来，不用对着坐标轴估
function Bars({ rows }: { rows: { name: string; n: number; color: string }[] }) {
  const max = Math.max(...rows.map((r) => r.n), 1)
  const sum = rows.reduce((s, r) => s + r.n, 0)
  return (
    <div className="bars">
      {rows.map((r) => (
        <div key={r.name} title={`${r.name} ${r.n.toLocaleString('zh-CN')}，占 ${((r.n / (sum || 1)) * 100).toFixed(1)}%`}>
          <span>{r.name}</span>
          <div><i style={{ width: `${(r.n / max) * 100}%`, background: r.color }} /></div>
          <b>{r.n.toLocaleString('zh-CN')}</b>
        </div>
      ))}
    </div>
  )
}
