import { Button, Card, Modal, Segmented, Space, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, success, type Page } from '../api'
import { matchMessage, StatusTag, usePaging } from '../components'
import { MATCH_STATUS, PAY_STATUS, fmtTime, money, type Invoice, type PO } from '../types'

type Tab = 'topay' | 'diff' | 'paid' | 'all' | 'wait'
const QUERY: Record<Tab, string> = { topay: '&match_status=2&pay_status=0', diff: '&match_status=3', paid: '&pay_status=1', all: '', wait: '' }

// 财务的应付发票：供应商开的发票一开出来就在这里，系统已经做完三单匹配。
// 匹配通过的才能放款；有差异的点"重新匹配"（申请人补收货以后再对一遍）。点订单号看收货单和发货单。
export default function Payables() {
  const [tab, setTab] = useState<Tab>('topay')
  const [data, setData] = useState<Page<Invoice>>()
  const pg = usePaging(data?.total, '张')
  const [waiting, setWaiting] = useState<number>() // 货已经收了、供应商还没开票的订单有几张
  useEffect(() => {
    api<Page<unknown>>('GET', '/purchase-orders?todo=invoice&page=1&size=1').then((r) => setWaiting(r.total))
  }, [])
  const load = () => api<Page<Invoice>>('GET', `/invoices?page=${pg.page}&size=${pg.size}${QUERY[tab]}`).then(setData)
  useEffect(() => {
    if (tab === 'wait') return // 等供应商开票的是订单，由下面的 Waiting 自己取
    setData(undefined)
    load()
  }, [tab, pg.page, pg.size])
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
      <Segmented value={tab} onChange={(v) => { setTab(v as Tab); pg.setPage(1) }} options={[
        { label: '待放款', value: 'topay' }, { label: '有差异', value: 'diff' }, { label: '已放款', value: 'paid' }, { label: '全部', value: 'all' },
        { label: `等供应商开票 ${waiting ?? ''}`, value: 'wait' },
      ]} />
    }>
      {tab === 'wait' ? <Waiting /> : (
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        locale={{ emptyText: tab === 'topay' && waiting ? `没有待放款的发票。有 ${waiting} 张订单已收货、供应商还没开票，看“等供应商开票”` : '没有发票' }}
        pagination={pg.props}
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
      )}
    </Card>
  )
}

// 等供应商开票：货已经收了、还没开（或没开完）发票的订单。收货不会自动生成发票，要供应商自己开，这里看得到在等谁
function Waiting() {
  const [data, setData] = useState<Page<PO>>()
  const pg = usePaging(data?.total, '张')
  useEffect(() => {
    api<Page<PO>>('GET', `/purchase-orders?todo=invoice&page=${pg.page}&size=${pg.size}`).then(setData)
  }, [pg.page, pg.size])
  return (
    <Table rowKey="id" dataSource={data?.list} loading={!data} pagination={pg.props} locale={{ emptyText: '收了货的都开过票了' }} columns={[
      { title: '订单', dataIndex: 'po_no', render: (v, r) => <Link to={`/purchase-orders/${r.id}`}>{v}</Link> },
      { title: '申请', dataIndex: 'pr_title' },
      { title: '等谁开票', dataIndex: 'supplier_name' },
      { title: '已收货、没开票', align: 'right', render: (_, r) => money(r.items!.reduce((s, it) => s + (it.received_qty - it.invoiced_qty) * Number(it.unit_price), 0).toFixed(2)) },
      { title: '下单时间', dataIndex: 'created_at', render: fmtTime },
    ]} />
  )
}
