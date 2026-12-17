import { Card, Col, Row, Statistic } from 'antd'
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Bar, BarChart, CartesianGrid, Cell, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api } from '../../api'
import { LEVEL_NAME, PR_STATUS } from '../../types'

type KV = { k: string; n: number }
type D = { pr_count: number; pr_amount: string; approved_amount: string; pending_suppliers: number; status_counts: KV[]; daily: KV[]; backlog: KV[] }

const STATUS_COLOR: Record<string, string> = { '1': '#bfbfbf', '2': '#1f6feb', '3': '#52c41a', '4': '#ff4d4f', '5': '#8c8c8c', '6': '#722ed1' }
const wan = (s: string) => (Number(s) / 10000).toFixed(1)

// 管理员看板：一次请求 GET /admin/dashboard，后端对 MySQL 做几条 COUNT / SUM / GROUP BY 拼成一个结果。
export default function Dashboard() {
  const nav = useNavigate()
  const [d, setD] = useState<D>()
  useEffect(() => {
    api<D>('GET', '/admin/dashboard').then(setD)
  }, [])
  if (!d) return <Card loading />

  const status = (d.status_counts ?? []).map((x) => ({ name: PR_STATUS[Number(x.k)]?.[0] ?? x.k, n: x.n, k: x.k }))
  const backlog = [1, 2, 3].map((l) => ({ name: LEVEL_NAME[l], n: (d.backlog ?? []).find((x) => x.k === String(l))?.n ?? 0 }))
  const daily = (d.daily ?? []).map((x) => ({ day: x.k.slice(5), n: x.n }))

  return (
    <Row gutter={[16, 16]}>
      <Col span={6}><Card><Statistic title="申请总数" value={d.pr_count} /></Card></Col>
      <Col span={6}><Card><Statistic title="申请总金额（万元，不含撤回）" value={wan(d.pr_amount)} /></Card></Col>
      <Col span={6}><Card><Statistic title="已批准金额（万元）" value={wan(d.approved_amount)} /></Card></Col>
      <Col span={6}>
        <Card hoverable onClick={() => nav('/admin/supplier-review')}>
          <Statistic title="供应商准入待审核（点击去审核）" value={d.pending_suppliers} styles={{ content: { color: d.pending_suppliers ? '#fa8c16' : undefined } }} />
        </Card>
      </Col>

      <Col span={24}>
        <Card title="近 30 天每天新建申请数" size="small">
          <ResponsiveContainer width="100%" height={240}>
            <LineChart data={daily}>
              <CartesianGrid strokeDasharray="3 3" />
              <XAxis dataKey="day" />
              <YAxis allowDecimals={false} />
              <Tooltip />
              <Line dataKey="n" name="新建申请" stroke="#1f6feb" dot={false} isAnimationActive={false} />
            </LineChart>
          </ResponsiveContainer>
        </Card>
      </Col>
      <Col span={12}>
        <Card title="申请状态分布" size="small">
          <ResponsiveContainer width="100%" height={240}>
            <BarChart data={status}>
              <CartesianGrid strokeDasharray="3 3" />
              <XAxis dataKey="name" />
              <YAxis />
              <Tooltip />
              <Bar dataKey="n" name="申请数" isAnimationActive={false}>
                {status.map((s) => <Cell key={s.k} fill={STATUS_COLOR[s.k]} />)}
              </Bar>
            </BarChart>
          </ResponsiveContainer>
        </Card>
      </Col>
      <Col span={12}>
        <Card title="待审批积压（按级别）" size="small">
          <ResponsiveContainer width="100%" height={240}>
            <BarChart data={backlog}>
              <CartesianGrid strokeDasharray="3 3" />
              <XAxis dataKey="name" />
              <YAxis allowDecimals={false} />
              <Tooltip />
              <Bar dataKey="n" name="待审批" fill="#fa8c16" isAnimationActive={false} />
            </BarChart>
          </ResponsiveContainer>
        </Card>
      </Col>
    </Row>
  )
}
