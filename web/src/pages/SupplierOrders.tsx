import { Card, Segmented, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type Page } from '../api'
import { StatusTag } from '../components'
import { MATCH_STATUS, PAY_STATUS, PO_STATUS, fmtTime, money, type Invoice, type PO } from '../types'

type Tab = 'ship' | 'invoice' | 'pay' | 'all'

// 供应商的"我的订单"：只有发给自己家的订单（后端按账号绑定的供应商过滤）。
// 待发货 = 还有物料没发完；待开票 = 有收了货还没开票的；待收款 = 发票匹配通过、财务还没放款。
export default function SupplierOrders() {
  const [tab, setTab] = useState<Tab>('ship')
  const [orders, setOrders] = useState<PO[]>()
  const [invoices, setInvoices] = useState<Invoice[]>()
  useEffect(() => {
    api<Page<PO>>('GET', '/purchase-orders?size=100').then((r) => setOrders(r.list))
    api<Page<Invoice>>('GET', '/invoices?size=100').then((r) => setInvoices(r.list))
  }, [])

  const open = (o: PO) => o.status === 1 || o.status === 2 || o.status === 3
  const toShip = (orders ?? []).filter((o) => open(o) && o.items!.some((it) => it.shipped_qty < it.quantity))
  const toInvoice = (orders ?? []).filter((o) => o.items!.some((it) => it.invoiced_qty < it.received_qty))
  const toPay = (invoices ?? []).filter((i) => i.match_status === 2 && i.pay_status === 0)
  const poColumns = [
    { title: '订单号', dataIndex: 'po_no', render: (v: string, r: PO) => <Link to={`/purchase-orders/${r.id}`}>{v}</Link> },
    { title: '物料', className: 'wrap', render: (_: unknown, r: PO) => r.items!.map((it) => `${it.material_name}：订 ${it.quantity}，发 ${it.shipped_qty}，收 ${it.received_qty}，开票 ${it.invoiced_qty}`).join('；') },
    { title: '金额', dataIndex: 'total_amount', align: 'right' as const, render: money },
    { title: '状态', dataIndex: 'status', render: (v: number) => <StatusTag map={PO_STATUS} value={v} /> },
    { title: '下单时间', dataIndex: 'created_at', render: fmtTime },
  ]
  return (
    <Card title="我的订单" extra={
      <Segmented value={tab} onChange={(v) => setTab(v as Tab)} options={[
        { label: `待发货 ${orders ? toShip.length : ''}`, value: 'ship' }, { label: `待开票 ${orders ? toInvoice.length : ''}`, value: 'invoice' },
        { label: `待收款 ${invoices ? toPay.length : ''}`, value: 'pay' }, { label: '全部订单', value: 'all' },
      ]} />
    }>
      {tab === 'pay' ? (
        <Table rowKey="id" dataSource={toPay} loading={!invoices} columns={[
          { title: '发票号', dataIndex: 'invoice_no', render: (v, r) => <Link to={`/invoices/${r.id}`}>{v}</Link> },
          { title: '订单号', dataIndex: 'po_no', render: (v, r) => <Link to={`/purchase-orders/${r.po_id}`}>{v}</Link> },
          { title: '金额', dataIndex: 'total_amount', align: 'right', render: money },
          { title: '匹配', dataIndex: 'match_status', render: (v) => <StatusTag map={MATCH_STATUS} value={v} /> },
          { title: '收款', dataIndex: 'pay_status', render: (v) => <StatusTag map={PAY_STATUS} value={v} /> },
        ]} />
      ) : (
        <Table rowKey="id" loading={!orders} columns={poColumns}
          dataSource={tab === 'ship' ? toShip : tab === 'invoice' ? toInvoice : orders} />
      )}
    </Card>
  )
}
