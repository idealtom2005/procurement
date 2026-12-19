import { Button, Card, Modal, Segmented, Space, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, success, type Page } from '../api'
import { matchMessage, StatusTag } from '../components'
import { MATCH_STATUS, PAY_STATUS, fmtTime, money, type Invoice } from '../types'

type Tab = 'topay' | 'diff' | 'paid' | 'all'
const QUERY: Record<Tab, string> = { topay: '&match_status=2&pay_status=0', diff: '&match_status=3', paid: '&pay_status=1', all: '' }

// 财务的应付发票：供应商开的发票一开出来就在这里，系统已经做完三单匹配。
// 匹配通过的才能放款；有差异的点"重新匹配"（申请人补收货以后再对一遍）。点订单号看收货单和发货单。
export default function Payables() {
  const [tab, setTab] = useState<Tab>('topay')
  const [page, setPage] = useState(1)
  const [data, setData] = useState<Page<Invoice>>()
  const load = () => api<Page<Invoice>>('GET', `/invoices?page=${page}&size=10${QUERY[tab]}`).then(setData)
  useEffect(() => {
    setData(undefined)
    load()
  }, [tab, page])
  const pay = (inv: Invoice) => Modal.confirm({
    title: `确认给 ${inv.supplier_name} 放款 ${money(inv.total_amount)}？`, content: '放款后不能撤销。',
    onOk: async () => { await api('POST', `/invoices/${inv.id}/pay`); success(`已给 ${inv.supplier_name} 放款 ${money(inv.total_amount)}`); load() },
  })
  const rematch = async (inv: Invoice) => {
    matchMessage(await api<Invoice>('POST', `/invoices/${inv.id}/rematch`))
    load()
  }
  return (
    <Card title="应付发票" extra={
      <Segmented value={tab} onChange={(v) => { setTab(v as Tab); setPage(1) }} options={[
        { label: '待放款', value: 'topay' }, { label: '有差异', value: 'diff' }, { label: '已放款', value: 'paid' }, { label: '全部', value: 'all' },
      ]} />
    }>
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        pagination={{ current: page, pageSize: 10, total: data?.total, onChange: setPage, showTotal: (t) => `共 ${t} 张` }}
        columns={[
          { title: '发票号', dataIndex: 'invoice_no', render: (v, r) => <Link to={`/invoices/${r.id}`}>{v}</Link> },
          { title: '订单（点开看收货单）', dataIndex: 'po_no', render: (v, r) => <Link to={`/purchase-orders/${r.po_id}`}>{v}</Link> },
          { title: '供应商', dataIndex: 'supplier_name' },
          { title: '金额', dataIndex: 'total_amount', align: 'right', render: money },
          { title: '三单匹配', dataIndex: 'match_status', render: (v) => <StatusTag map={MATCH_STATUS} value={v} /> },
          { title: '差异', className: 'wrap', dataIndex: 'match_note' },
          { title: '付款', dataIndex: 'pay_status', render: (v, r) => <>{<StatusTag map={PAY_STATUS} value={v} />}{r.paid_at ? fmtTime(r.paid_at) : ''}</> },
          {
            title: '操作', className: 'act', render: (_, r) => (
              <Space>
                {r.match_status === 2 && r.pay_status === 0 && <Button size="small" type="primary" onClick={() => pay(r)}>放款</Button>}
                {r.match_status !== 2 && <Button size="small" onClick={() => rematch(r)}>重新匹配</Button>}
              </Space>
            ),
          },
        ]} />
    </Card>
  )
}
