import { Card, Segmented, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type Page } from '../api'
import { StatusTag, usePaging } from '../components'
import { MATCH_STATUS, PAY_STATUS, PO_STATUS, fmtTime, money, type Invoice, type PO } from '../types'

type Tab = 'ship' | 'invoice' | 'pay' | 'all'
const TABS: [Tab, string, string][] = [ // 标签、名字、查哪个接口（筛选在后端做，订单再多数量也是准的）
  ['ship', '待发货', '/purchase-orders?todo=ship'],
  ['invoice', '待开票', '/purchase-orders?todo=invoice'],
  ['pay', '待收款', '/invoices?match_status=2&pay_status=0'],
  ['all', '全部订单', '/purchase-orders?'],
]

// 供应商的"我的订单"：只有发给自己家的订单（后端按账号绑定的供应商过滤）。
// 待发货 = 还有物料没发完；待开票 = 有收了货还没开票的；待收款 = 发票匹配通过、财务还没放款。
export default function SupplierOrders() {
  const [tab, setTab] = useState<Tab>('ship')
  const [data, setData] = useState<{ tab: Tab; total: number; orders: PO[]; invoices: Invoice[] }>()
  const [counts, setCounts] = useState<Partial<Record<Tab, number>>>({})
  const pg = usePaging(data?.total)
  useEffect(() => { // 每个标签上的数量：只要总数，所以每样取 1 条
    TABS.forEach(([t, , url]) => api<Page<unknown>>('GET', `${url}&page=1&size=1`).then((r) => setCounts((c) => ({ ...c, [t]: r.total }))))
  }, [])
  useEffect(() => {
    let stale = false // 很快切了标签：先发的请求后回来，结果不要
    const url = TABS.find(([t]) => t === tab)![2]
    api<Page<PO & Invoice>>('GET', `${url}&page=${pg.page}&size=${pg.size}`).then((r) => {
      if (!stale) setData({ tab, total: r.total, orders: tab === 'pay' ? [] : r.list, invoices: tab === 'pay' ? r.list : [] })
    })
    return () => { stale = true }
  }, [tab, pg.page, pg.size])
  const loading = data?.tab !== tab

  const poColumns = [
    { title: '订单号', dataIndex: 'po_no', render: (v: string, r: PO) => <Link to={`/purchase-orders/${r.id}`}>{v}</Link> },
    { title: '物料', className: 'wrap', render: (_: unknown, r: PO) => r.items!.map((it) => `${it.material_name}：订 ${it.quantity}，发 ${it.shipped_qty}，收 ${it.received_qty}，开票 ${it.invoiced_qty}`).join('；') },
    { title: '金额', dataIndex: 'total_amount', align: 'right' as const, render: money },
    { title: '状态', dataIndex: 'status', render: (v: number) => <StatusTag map={PO_STATUS} value={v} /> },
    { title: '下单时间', dataIndex: 'created_at', render: fmtTime },
  ]
  return (
    <Card title={<>我的订单{tab === 'ship' && !!counts.invoice && (
      <button className="title-hint" onClick={() => { setTab('invoice'); pg.setPage(1) }}>有 {counts.invoice} 张已收货、等你开发票</button>)}</>} extra={
      <Segmented value={tab} onChange={(v) => { setTab(v as Tab); pg.setPage(1) }}
        options={TABS.map(([t, name]) => ({ label: `${name} ${counts[t] ?? ''}`, value: t }))} />
    }>
      {tab === 'pay' ? (
        <Table rowKey="id" dataSource={data?.invoices} loading={loading} pagination={pg.props} columns={[
          { title: '发票号', dataIndex: 'invoice_no', render: (v, r) => <Link to={`/invoices/${r.id}`}>{v}</Link> },
          { title: '订单号', dataIndex: 'po_no', render: (v, r) => <Link to={`/purchase-orders/${r.po_id}`}>{v}</Link> },
          { title: '金额', dataIndex: 'total_amount', align: 'right', render: money },
          { title: '匹配', dataIndex: 'match_status', render: (v) => <StatusTag map={MATCH_STATUS} value={v} /> },
          { title: '收款', dataIndex: 'pay_status', render: (v) => <StatusTag map={PAY_STATUS} value={v} /> },
        ]} />
      ) : (
        <Table rowKey="id" loading={loading} columns={poColumns} dataSource={data?.orders} pagination={pg.props} />
      )}
    </Card>
  )
}
