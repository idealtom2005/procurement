import { Button, Card, Descriptions, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { api, success } from '../api'
import { useAuth } from '../auth'
import { matchMessage, StatusTag } from '../components'
import { MATCH_STATUS, PAY_STATUS, fmtTime, money, type Invoice } from '../types'

export default function InvoiceDetail() {
  const { id } = useParams()
  const { can } = useAuth()
  const [inv, setInv] = useState<Invoice>()
  const load = () => api<Invoice>('GET', `/invoices/${id}`).then(setInv)
  useEffect(() => {
    load()
  }, [id])
  if (!inv) return <Card loading />
  return (
    <Card title={`发票 ${inv.invoice_no}`} extra={can('invoice:pay') && (inv.match_status !== 2
      ? <Button onClick={() => api<Invoice>('POST', `/invoices/${id}/rematch`).then((r) => { matchMessage(r); setInv(r) })}>重新匹配</Button>
      : inv.pay_status === 0 && <Button type="primary" onClick={() => api('POST', `/invoices/${id}/pay`).then(() => { success(`已放款 ${money(inv.total_amount)}`); load() })}>放款</Button>)}>
      <Descriptions column={2} items={[
        { label: '订单', children: <Link to={`/purchase-orders/${inv.po_id}`}>查看订单</Link> },
        { label: '开票日期', children: inv.invoice_date.slice(0, 10) },
        { label: '金额', children: money(inv.total_amount) },
        { label: '匹配结果', children: <StatusTag map={MATCH_STATUS} value={inv.match_status} /> },
        { label: '付款', children: <><StatusTag map={PAY_STATUS} value={inv.pay_status} /> {fmtTime(inv.paid_at)}</> },
        { label: '差异说明', children: inv.match_note || '-' },
      ]} />
      <Table rowKey="po_item_id" size="small" pagination={false} dataSource={inv.items} columns={[
        { title: '订单行', dataIndex: 'po_item_id' },
        { title: '数量', dataIndex: 'quantity', align: 'right' },
        { title: '单价', dataIndex: 'unit_price', align: 'right', render: money },
        { title: '金额', dataIndex: 'amount', align: 'right', render: money },
      ]} />
    </Card>
  )
}
