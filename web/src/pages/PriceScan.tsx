// 异常交易扫描（审批人、管理员）：点"开始扫描" → 后端挑出价格偏离大的成交 → DeepSeek 查数据调研、给结论和依据。
// 页面上的价格、百分比、"引入人是不是采购员"都是数据库里的；结论、风险、依据的文字是 DeepSeek 写的。
import { AlertFilled, CheckCircleFilled, DownOutlined, FireFilled, TeamOutlined, WalletFilled } from '@ant-design/icons'
import { App, Button, Card, Empty, Pagination, Progress, Segmented, Table } from 'antd'
import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { api, BASE, getToken, readSSE } from '../api'
import { useAuth } from '../auth'
import { CountUp, IconTile, Pill, SHORT_PAGES } from '../components'
import type { Tint } from '../theme'
import { fmtTime, money } from '../types'

type Item = {
  id: number; po_item_id: number; po_id: number; po_no: string; material_id: number; material_name: string; spec: string; unit: string
  supplier_id: number; supplier_name: string; buyer_name: string; introduced_by: string; reviewed_by: string; self_introduced: boolean
  unit_price: string; baseline_price: string; peer_price: string | null; deviation_pct: string; quantity: number; price_reason: string; deal_at: string
  verdict: 1 | 2 | 3; level: number; reason: string; evidence: { source: string; text: string; verified: boolean }[]; steps: string[]
}
type Deal = { po_item_id: number; material_id: number; supplier_name: string; buyer_name: string; unit_price: string; created_at: string }
type Scan = {
  id: number; model: string; days: number; deal_count: number; material_count: number; candidate_count: number; skipped_count: number
  duration_ms: number; created_at: string; created_by_name: string; items: Item[]; deals: Deal[]
}
// 后端推来的进度（internal/service/pricescan.go 的 ScanEvent）
type Event = { type: 'start' | 'step' | 'material' | 'done' | 'error'; material?: string; text?: string; total?: number; data?: Scan }
type Live = { total: number; done: number; log: { material: string; text: string }[] }

const LEVEL: Record<number, [string, string]> = { 1: ['低风险', 'default'], 2: ['中风险', 'warning'], 3: ['高风险', 'error'] }
const extra = (it: Item) => Math.max(0, Number(it.unit_price) - Number(it.baseline_price)) * it.quantity // 比参照价多付了多少
const yuan = (n: number) => money(n.toFixed(2))

export default function PriceScan() {
  const { message } = App.useApp()
  const [scan, setScan] = useState<Scan | null>() // undefined = 正在读，null = 还没扫过
  const [live, setLive] = useState<Live | null>(null) // 正在扫描时的进度
  const [tab, setTab] = useState<'bad' | 'ok'>('bad')
  const [page, setPage] = useState(1) // 结果卡片每页 10 笔
  useEffect(() => {
    api<Scan | null>('GET', '/price-scans/latest').then(setScan, () => setScan(null))
  }, [])

  const run = async () => {
    setLive({ total: 0, done: 0, log: [] })
    let finished = false
    try {
      const resp = await fetch(BASE + 'api/v1/price-scans', { method: 'POST', headers: { Authorization: 'Bearer ' + getToken() } })
      if (!resp.headers.get('Content-Type')?.includes('event-stream')) { // 还没开始就被拒绝：别人正在扫、没配密钥
        const j = await resp.json().catch(() => ({ msg: '服务器出错（' + resp.status + '）' }))
        throw new Error(j.msg)
      }
      await readSSE<Event>(resp, (e) => {
        if (e.type === 'start') setLive((l) => l && { ...l, total: e.total ?? 0 })
        if (e.type === 'material') setLive((l) => l && { ...l, done: l.done + 1 })
        if (e.type === 'step') setLive((l) => l && { ...l, log: [...l.log, { material: e.material!, text: e.text! }].slice(-6) })
        if (e.type === 'error') throw new Error(e.text)
        if (e.type === 'done') {
          finished = true
          setScan(e.data!)
          message.success(`扫描完成，发现 ${e.data!.items.filter((i) => i.verdict === 1).length} 笔异常`)
          setTab('bad')
          setPage(1)
        }
      })
      if (!finished) throw new Error('连接断了。扫描可能还在后台进行，过一两分钟刷新页面看结果')
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err), 6)
    } finally {
      setLive(null)
    }
  }

  if (scan === undefined) return <Card loading />
  const items = scan?.items ?? []
  const bad = items.filter((i) => i.verdict !== 2) // 没有结论的也放这边，要人看
  const ok = items.filter((i) => i.verdict === 2)
  const abnormal = items.filter((i) => i.verdict === 1)
  const list = tab === 'bad' ? bad : ok

  return (
    <div className="scan">
      <Card>
        <div className="scan-top">
          <span className={'radar' + (live ? ' on' : '')} aria-hidden />
          <div>
            <h2>异常交易扫描</h2>
            <p>{live ? '正在调研，通常不到一分钟' : scan
              ? `上次扫描：${fmtTime(scan.created_at)}，${scan.created_by_name} 扫了近 ${scan.days} 天的 ${scan.deal_count} 笔成交，调研了其中 ${scan.candidate_count} 笔价格偏离大的`
              : '还没扫描过。DeepSeek 会查历史成交、供应商档案和采购员的经手记录，找出可疑的成交价并给出依据'}</p>
          </div>
          <Button type="primary" size="large" loading={!!live} onClick={run}>{live ? '扫描中' : scan ? '重新扫描' : '开始扫描'}</Button>
        </div>
        {live && (
          <div className="scan-live" role="status">
            <Progress percent={live.total ? Math.round((live.done / live.total) * 100) : 0} format={() => `${live.done}/${live.total} 个物料`} strokeColor="#9a45dd" />
            <ul>{live.log.map((x, i) => <li key={live.log.length + '-' + i + x.text}><b>{x.material}</b> {x.text}</li>)}</ul>
          </div>
        )}
      </Card>

      {scan && (
        <>
          <div className="stats">
            <Stat tint="pink" icon={<AlertFilled />} label="异常交易" value={abnormal.length} unit="笔" />
            <Stat tint="orange" icon={<FireFilled />} label="其中高风险" value={abnormal.filter((i) => i.level === 3).length} unit="笔" />
            <Stat tint="indigo" icon={<WalletFilled />} label="比参照价多付" value={abnormal.reduce((s, i) => s + extra(i), 0)} unit="元" />
            <Stat tint="purple" icon={<TeamOutlined />} label="引入人自己下的单" value={abnormal.filter((i) => i.self_introduced).length} unit="笔" />
          </div>
          {abnormal.length > 0 && <Suppliers items={abnormal} />}
          <Card title="调研结果" size="small" extra={
            <Segmented value={tab} onChange={(v) => { setTab(v as 'bad' | 'ok'); setPage(1) }}
              options={[{ label: `需要处理 ${bad.length}`, value: 'bad' }, { label: `判为正常 ${ok.length}`, value: 'ok' }]} />
          }>
            <span className="deal-meta">
              参照价是同一物料其他成交的中位数。结论由 {scan.model || 'DeepSeek'} 给出，只是线索，处理前请核实。
              {scan.skipped_count > 0 && ` 还有 ${scan.skipped_count} 笔这次没来得及调研。`}
            </span>
          </Card>
          {list.length === 0 && <Card><Empty description={tab === 'bad' ? '没有发现异常交易' : '没有判为正常的'} /></Card>}
          {list.slice((page - 1) * 10, page * 10).map((it) => <DealCard key={it.id} it={it} deals={scan.deals.filter((d) => d.material_id === it.material_id)} />)}
          {list.length > 10 && <Pagination align="end" current={page} pageSize={10} total={list.length} onChange={setPage} showSizeChanger={false} showTotal={(t) => `共 ${t} 笔`} />}
        </>
      )}
    </div>
  )
}

function Stat({ tint, icon, label, value, unit }: { tint: Tint; icon: ReactNode; label: string; value: number; unit: string }) {
  return (
    <div className={`stat stat-${tint}`}>
      <span className="stat-top"><IconTile tint={tint} size={40}>{icon}</IconTile></span>
      <span className="stat-num"><CountUp value={value} /><small>{unit}</small></span>
      <span className="stat-label">{label}</span>
    </div>
  )
}

// 按供应商汇总异常：谁引入的、谁下的单。同一个人引入、又反复高价下单，是最该先看的
function Suppliers({ items }: { items: Item[] }) {
  const rows = [...new Set(items.map((i) => i.supplier_id))].map((id) => items.filter((i) => i.supplier_id === id)).map((g) => ({
    ...g[0], n: g.length, self: g.filter((i) => i.self_introduced).length, buyers: [...new Set(g.map((i) => i.buyer_name))].join('、'), more: g.reduce((s, i) => s + extra(i), 0),
  })).sort((a, b) => b.self - a.self || b.n - a.n)
  return (
    <Card title="供应商关联" size="small">
      <Table rowKey="supplier_id" size="small" pagination={SHORT_PAGES} dataSource={rows} columns={[
        { title: '供应商', dataIndex: 'supplier_name' },
        { title: '引入人', dataIndex: 'introduced_by', render: (v) => v || '-' },
        { title: '审核人', dataIndex: 'reviewed_by', render: (v) => v || '-' },
        { title: '异常单的采购员', dataIndex: 'buyers' },
        { title: '异常', dataIndex: 'n', align: 'right', render: (v) => `${v} 笔` },
        { title: '多付', dataIndex: 'more', align: 'right', render: yuan },
        { title: '关联', dataIndex: 'self', render: (v) => (v === 0 ? <Pill>引入人没有下单</Pill>
          : <Pill color={v > 1 ? 'error' : 'warning'} dot>{v} 笔是引入人自己下的单</Pill>) },
      ]} />
    </Card>
  )
}

function DealCard({ it, deals }: { it: Item; deals: Deal[] }) {
  const { can } = useAuth()
  const [open, setOpen] = useState(false)
  const dev = Number(it.deviation_pct)
  const [text, color] = it.verdict === 1 ? LEVEL[it.level] : it.verdict === 2 ? ['正常', 'success'] : ['没有结论', 'warning']
  return (
    <section className={'deal' + (open ? ' open' : '')}>
      <button onClick={() => setOpen(!open)} aria-expanded={open}>
        <div>
          <div className="deal-tags">
            <Pill color={color} dot>{text}</Pill>
            {it.self_introduced && <Pill color={it.verdict === 1 ? 'purple' : 'default'}>供应商由该采购员引入</Pill>}
          </div>
          <h3>{it.material_name} {it.spec}</h3>
          <span className="deal-meta">{fmtTime(it.deal_at).slice(0, 10)}　{it.supplier_name}　采购员 {it.buyer_name}　{it.quantity} {it.unit}</span>
        </div>
        <div className="deal-price">
          <b>{money(it.unit_price)}</b>
          <span>参照价 {money(it.baseline_price)}，{dev > 0 ? '高' : '低'} {Math.abs(dev)}%</span>
        </div>
        <DownOutlined className="chev" />
        <span className="deal-why">{it.reason}</span>
      </button>
      {open && (
        <div className="deal-body">
          <div><h4>依据</h4>
            {it.evidence.length === 0 ? <span className="deal-meta">没有</span> : (
              <ul className="evidence">
                {it.evidence.map((e, i) => (
                  <li key={i}><span>{e.source}</span><div>{e.text}{!e.verified && <em>这条里有数字没在查询结果里找到，请核对</em>}</div></li>
                ))}
              </ul>
            )}
          </div>
          <div><h4>这个物料的成交价走势</h4><Trend deals={deals} mark={it.po_item_id} /></div>
          {it.steps.length > 0 && (
            <div><h4>DeepSeek 查了什么</h4><div className="steps-line">{it.steps.map((s) => <span className="step" key={s}><CheckCircleFilled />{s}</span>)}</div></div>
          )}
          <span className="deal-meta">
            供应商由 {it.introduced_by || '（没有记录）'} 引入、{it.reviewed_by || '（没有记录）'} 审核。订单 {can('po:read') ? <Link to={`/purchase-orders/${it.po_id}`}>{it.po_no}</Link> : it.po_no}
            {it.price_reason && `。采购员备注：${it.price_reason}`}
          </span>
        </div>
      )}
    </section>
  )
}

const COLORS = ['#2a78d6', '#eb6834', '#1baf7a', '#eda100'] // 一家供应商一个颜色，固定顺序

// 每家供应商一条线，这一笔用大圆点标出来
function Trend({ deals, mark }: { deals: Deal[]; mark: number }) {
  const names = [...new Set(deals.map((d) => d.supplier_name))].sort()
  const data = deals.map((d) => ({ t: new Date(d.created_at).getTime(), [d.supplier_name]: Number(d.unit_price), id: d.po_item_id, d }))
  const day = (t: number) => fmtTime(new Date(t).toISOString()).slice(5, 10)
  return (
    <>
      <div className="legend">{names.map((n, i) => <span key={n}><i style={{ background: COLORS[i % 4] }} />{n}</span>)}</div>
      <ResponsiveContainer width="100%" height={220}>
        <LineChart data={data} margin={{ top: 14, right: 16, left: 0, bottom: 0 }}>
          <CartesianGrid vertical={false} stroke="#e6e8f0" />
          <XAxis dataKey="t" type="number" domain={['dataMin', 'dataMax']} tickFormatter={day} tickLine={false} axisLine={false} tick={{ fontSize: 12, fill: '#62656f' }} tickMargin={8} padding={{ left: 8, right: 8 }} />
          <YAxis domain={[0, 'auto']} tickLine={false} axisLine={false} tick={{ fontSize: 12, fill: '#62656f' }} />
          <Tooltip cursor={false} content={({ active, payload }) => {
            const d = active && (payload?.[0]?.payload?.d as Deal | undefined)
            return d ? <div className="chart-tip"><span>{fmtTime(d.created_at).slice(0, 10)} {d.supplier_name}，{d.buyer_name} 下单</span><b>{money(d.unit_price)}</b></div> : null
          }} />
          {names.map((n, i) => (
            <Line key={n} dataKey={n} stroke={COLORS[i % 4]} strokeWidth={2} connectNulls isAnimationActive={false} activeDot={{ r: 6 }}
              dot={({ cx, cy, payload }) => cy == null ? <g key={payload.id} /> : (
                <circle key={payload.id} cx={cx} cy={cy} r={payload.id === mark ? 8 : 4} fill={payload.id === mark ? '#e5383b' : COLORS[i % 4]} stroke="#fff" strokeWidth={2} />
              )} />
          ))}
        </LineChart>
      </ResponsiveContainer>
      <div className="legend"><span><i style={{ background: '#e5383b', width: 10, height: 10 }} />红点是这一笔</span></div>
    </>
  )
}
