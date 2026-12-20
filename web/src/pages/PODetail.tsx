import { Alert, Button, Card, DatePicker, Descriptions, Form, Input, InputNumber, Modal, Select, Space, Table, Typography } from 'antd'
import dayjs from 'dayjs'
import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, idemKey, success } from '../api'
import { useAuth } from '../auth'
import { matchMessage, Pill, StatusTag } from '../components'
import { NextStep, poStep } from '../nextStep'
import PriceHistory from './PriceHistory'
import { MATCH_STATUS, PAY_STATUS, PO_STATUS, fmtTime, money, type Invoice, type MaterialQuotes, type PO } from '../types'

// 订单详情：同一个页面，按角色出现不同的动作
//   采购员：待下单 → 比价下单（每个物料选一家报价，按供应商拆成几张订单）
//   供应商：发货（按物料分批）、开发票（只能开已收货的数量，单价锁定为订单价）
//   财务：看发货单、收货单、发票和三单匹配结果，重新匹配、放款
// 申请人不在这里收货：在申请详情里按物料收（后端分到各张订单）
export default function PODetail() {
  const { id } = useParams()
  const { can } = useAuth()
  const nav = useNavigate()
  const [po, setPO] = useState<PO>()
  const [modal, setModal] = useState<'' | 'order' | 'ship' | 'invoice'>('')
  const [history, setHistory] = useState<{ id: number; name: string }>()
  const load = () => api<PO>('GET', `/purchase-orders/${id}`).then(setPO)
  useEffect(() => {
    load()
  }, [id])
  if (!po) return <Card loading />

  const isSupplier = can('supplier:order')
  const canShip = isSupplier && (po.status === 1 || po.status === 2) && po.items!.some((it) => it.shipped_qty < it.quantity)
  const canInvoice = isSupplier && po.items!.some((it) => it.invoiced_qty < it.received_qty)
  const done = () => {
    setModal('')
    load()
  }
  const name = (poItemID: number) => po.items!.find((x) => x.id === poItemID)?.material_name
  const itemsText = (items: { po_item_id: number; quantity: number }[]) => items.map((i) => `${name(i.po_item_id)} × ${i.quantity}`).join('；')

  return (
    <Space orientation="vertical" style={{ width: '100%' }} size="middle">
      <Card title={`订单 ${po.po_no}`} extra={
        <Space>
          {po.status === 0 && can('po:write') && <Button type="primary" onClick={() => setModal('order')}>比价下单</Button>}
          {canShip && <Button type="primary" onClick={() => setModal('ship')}>发货</Button>}
          {canInvoice && <Button onClick={() => setModal('invoice')}>开发票</Button>}
        </Space>
      }>
        <NextStep step={poStep(po, can)} />
        <Descriptions column={3} items={[
          { label: '申请', children: isSupplier ? po.pr_title : <Link to={`/purchase-requests/${po.pr_id}`}>{po.pr_title || po.pr_no}</Link> },
          { label: '供应商', children: po.supplier_name || '（待选）' },
          { label: '状态', children: <StatusTag map={PO_STATUS} value={po.status} /> },
          { label: '总金额', children: po.status === 0 ? '-' : money(po.total_amount) },
          { label: '采购员', children: po.buyer_name || '（还没下单）' },
          { label: '创建时间', children: fmtTime(po.created_at) },
        ]} />
        <Table rowKey="id" size="small" pagination={false} dataSource={po.items} columns={[
          { title: '物料（下单时的快照）', dataIndex: 'material_name', render: (v, r) => `${v} ${r.spec}` },
          { title: '订购', dataIndex: 'quantity', align: 'right', render: (v, r) => `${v} ${r.unit}` },
          { title: '成交单价', dataIndex: 'unit_price', align: 'right', render: (v) => (po.status === 0 ? '-' : money(v)) },
          { title: '已发', dataIndex: 'shipped_qty', align: 'right', render: (v, r) => (v < r.quantity && po.status !== 0 ? <>{v} <Pill color="orange">待发 {r.quantity - v}</Pill></> : v) },
          { title: '已收', dataIndex: 'received_qty', align: 'right' },
          { title: '已开票', dataIndex: 'invoiced_qty', align: 'right' },
          { title: '没选最低价的理由', className: 'wrap', dataIndex: 'price_reason' },
          ...(isSupplier ? [] : [{ title: '', className: 'act', render: (_: unknown, r: { material_id: number; material_name: string }) =>
            <Button type="link" size="small" onClick={() => setHistory({ id: r.material_id, name: r.material_name })}>报价和历史价</Button> }]),
        ]} />
      </Card>

      <Card title="发货单（供应商发）" size="small">
        <Table rowKey="id" size="small" pagination={false} dataSource={po.shipments} locale={{ emptyText: '还没发货' }} columns={[
          { title: '发货单号', dataIndex: 'ship_no' },
          { title: '时间', dataIndex: 'shipped_at', render: fmtTime },
          { title: '明细', className: 'wrap', dataIndex: 'items', render: itemsText },
        ]} />
      </Card>

      <Card title="收货单（申请人收）" size="small">
        <Table rowKey="id" size="small" pagination={false} dataSource={po.receipts} locale={{ emptyText: '还没收货' }} columns={[
          { title: '收货单号', dataIndex: 'gr_no' },
          { title: '时间', dataIndex: 'received_at', render: fmtTime },
          { title: '明细', className: 'wrap', dataIndex: 'items', render: itemsText },
        ]} />
      </Card>

      <Card title="发票、三单匹配和放款" size="small">
        <Table rowKey="id" size="small" pagination={false} dataSource={po.invoices} locale={{ emptyText: '还没开发票' }} columns={[
          { title: '发票号', dataIndex: 'invoice_no', render: (v, r) => <Link to={`/invoices/${r.id}`}>{v}</Link> },
          { title: '金额', dataIndex: 'total_amount', align: 'right', render: money },
          { title: '三单匹配', dataIndex: 'match_status', render: (v) => <StatusTag map={MATCH_STATUS} value={v} /> },
          { title: '差异', className: 'wrap', dataIndex: 'match_note' },
          { title: '付款', dataIndex: 'pay_status', render: (v) => <StatusTag map={PAY_STATUS} value={v} /> },
          {
            title: '', className: 'act', render: (_, r) => can('invoice:pay') && (
              <Space>
                {r.match_status !== 2 && <Button size="small" onClick={() => api<Invoice>('POST', `/invoices/${r.id}/rematch`).then((x) => { matchMessage(x); load() })}>重新匹配</Button>}
                {r.match_status === 2 && r.pay_status === 0 && (
                  <Button size="small" type="primary" onClick={() => Modal.confirm({
                    title: `确认放款 ${money(r.total_amount)}？`, content: '放款后不能撤销。',
                    onOk: () => api('POST', `/invoices/${r.id}/pay`).then(() => { success(`已放款 ${money(r.total_amount)}`); load() }),
                  })}>放款</Button>
                )}
              </Space>
            ),
          },
        ]} />
      </Card>

      {modal === 'order' && <OrderModal po={po} onClose={() => setModal('')} onDone={() => { setModal(''); nav(`/purchase-requests/${po.pr_id}`) }} />}
      {modal === 'ship' && <ShipModal po={po} onClose={() => setModal('')} onDone={done} />}
      {modal === 'invoice' && <InvoiceModal po={po} onClose={() => setModal('')} onDone={done} />}
      {history && <PriceHistory materialID={history.id} name={history.name} onClose={() => setHistory(undefined)} />}
    </Space>
  )
}

type ModalProps = { po: PO; onClose: () => void; onDone: () => void }

// 比价下单：每个物料一行，下拉框是各家的报价（最低的标出来），旁边是历史最低成交价。
// 默认选最低的；选了别家就必须写理由。成交价就是报价，不能改。提交后后端按供应商拆成几张订单。
function OrderModal({ po, onClose, onDone }: ModalProps) {
  const [quotes, setQuotes] = useState<Record<number, MaterialQuotes>>({})
  const [chosen, setChosen] = useState<Record<number, number>>({})
  const [reasons, setReasons] = useState<Record<number, string>>({})
  const [key] = useState(idemKey)
  useEffect(() => {
    Promise.all(po.items!.map((it) => api<MaterialQuotes>('GET', `/materials/${it.material_id}/quotes`).then((q) => [it.material_id, q] as const)))
      .then((rows) => {
        setQuotes(Object.fromEntries(rows))
        setChosen(Object.fromEntries(rows.filter(([, q]) => q.quotes?.length).map(([mid, q]) => [mid, q.quotes![0].supplier_id]))) // 默认最低价
      })
  }, [])
  const priceOf = (mid: number) => quotes[mid]?.quotes?.find((q) => q.supplier_id === chosen[mid])?.price
  const notLowest = (mid: number) => priceOf(mid) !== undefined && priceOf(mid) !== quotes[mid]?.min_price
  const total = po.items!.reduce((s, it) => s + Number(priceOf(it.material_id) ?? 0) * it.quantity, 0)
  const suppliers = new Set(Object.values(chosen))
  // 不能下单的情况：报价还没加载完、有物料没人报价、没选最低价又没写理由
  const loaded = po.items!.every((it) => quotes[it.material_id])
  const noQuote = po.items!.filter((it) => quotes[it.material_id] && !quotes[it.material_id].quotes?.length).map((it) => it.material_name)
  const needReason = po.items!.some((it) => notLowest(it.material_id) && !reasons[it.material_id]?.trim())
  const blocked = !loaded ? '加载报价中' : noQuote.length ? `${noQuote.join('、')} 没有报价` : needReason ? '请填写没选最低价的理由' : ''
  const ok = async () => {
    await api('POST', '/purchase-orders', {
      pr_id: po.pr_id,
      items: po.items!.map((it) => ({ material_id: it.material_id, supplier_id: chosen[it.material_id], reason: reasons[it.material_id] ?? '' })),
    }, { 'Idempotency-Key': key })
    success(`下单成功，共 ${suppliers.size} 张订单`)
    onDone()
  }
  return (
    <Modal open title="比价下单：每个物料选一家报价" onOk={ok} onCancel={onClose} width={860}
      okText={blocked ? `不能下单：${blocked}` : `确认下单（拆成 ${suppliers.size} 张订单）`} okButtonProps={{ disabled: !!blocked }}>
      <Table rowKey="id" size="small" pagination={false} dataSource={po.items} columns={[
        { title: '物料', dataIndex: 'material_name', render: (v, r) => `${v} × ${r.quantity}${r.unit}` },
        {
          title: '选供应商（报价从低到高）', render: (_, r) => {
            const q = quotes[r.material_id]
            if (q && !q.quotes?.length) return <Typography.Text type="danger">没有启用供应商报价，不能下单</Typography.Text>
            return (
              <Select style={{ width: 260 }} value={chosen[r.material_id]} loading={!q}
                onChange={(v) => setChosen({ ...chosen, [r.material_id]: v })}
                options={q?.quotes?.map((x) => ({ value: x.supplier_id, label: `${x.supplier_name} ${money(x.price)}${x.price === q.min_price ? '（最低）' : ''}` }))} />
            )
          },
        },
        { title: '历史最低成交价', render: (_, r) => (quotes[r.material_id]?.hist_min_price ? money(quotes[r.material_id].hist_min_price) : '-') },
        { title: '小计', align: 'right', render: (_, r) => money(String(Number(priceOf(r.material_id) ?? 0) * r.quantity)) },
        {
          title: '没选最低价的理由', render: (_, r) => notLowest(r.material_id) ? (
            <Input status={reasons[r.material_id] ? '' : 'error'} placeholder="必填，如：交期更快" style={{ width: 180 }}
              value={reasons[r.material_id]} onChange={(e) => setReasons({ ...reasons, [r.material_id]: e.target.value })} />
          ) : '-',
        },
      ]} />
      <Alert style={{ marginTop: 12 }} type="info" showIcon title={`合计 ${money(String(total))}。成交价就是所选供应商的报价，不谈价；同一家供应商的物料合成一张订单。`} />
    </Modal>
  )
}

// 发货：每个物料填这次发多少，默认是剩下没发的全部；可以分几次发
function ShipModal({ po, onClose, onDone }: ModalProps) {
  const [form] = Form.useForm()
  const [key] = useState(idemKey)
  const ok = async () => {
    const v = await form.validateFields()
    const items = po.items!.map((it) => ({ po_item_id: it.id, quantity: v['q' + it.id] ?? 0 })).filter((x) => x.quantity > 0)
    await api('POST', `/purchase-orders/${po.id}/shipments`, { items }, { 'Idempotency-Key': key })
    success(`发货成功，共 ${items.reduce((s, x) => s + x.quantity, 0)} 件`)
    onDone()
  }
  return (
    <Modal open title="发货（可以分批发）" onOk={ok} onCancel={onClose} okText="确认发货">
      <Form form={form} layout="vertical" initialValues={Object.fromEntries(po.items!.map((it) => ['q' + it.id, it.quantity - it.shipped_qty]))}>
        {po.items!.map((it) => (
          <Form.Item key={it.id} name={'q' + it.id} label={`${it.material_name}：订 ${it.quantity}，已发 ${it.shipped_qty}，本次发`}>
            <InputNumber min={0} max={it.quantity - it.shipped_qty} />
          </Form.Item>
        ))}
      </Form>
    </Modal>
  )
}

// 开发票：只能开"已收货、还没开票"的数量，单价按订单价（后端也锁定）。开完系统自动三单匹配
function InvoiceModal({ po, onClose, onDone }: ModalProps) {
  const [form] = Form.useForm()
  const ok = async () => {
    const v = await form.validateFields()
    const inv = await api<Invoice>('POST', '/invoices', {
      invoice_no: v.invoice_no, po_id: po.id, invoice_date: v.invoice_date.format('YYYY-MM-DD'),
      items: po.items!.map((it) => ({ po_item_id: it.id, quantity: v['q' + it.id] ?? 0 })).filter((x) => x.quantity > 0),
    })
    matchMessage(inv, '发票已开，')
    onDone()
  }
  const init: Record<string, unknown> = { invoice_date: dayjs() }
  po.items!.forEach((it) => (init['q' + it.id] = it.received_qty - it.invoiced_qty))
  return (
    <Modal open title="开发票（只能开已收货的数量）" onOk={ok} onCancel={onClose} okText="开票" width={560}>
      <Form form={form} layout="vertical" initialValues={init}>
        <Space>
          <Form.Item name="invoice_no" label="发票号" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="invoice_date" label="开票日期" rules={[{ required: true }]}><DatePicker /></Form.Item>
        </Space>
        {po.items!.map((it) => (
          <Form.Item key={it.id} name={'q' + it.id} label={`${it.material_name}：单价 ${money(it.unit_price)}（订单价），可开 ${it.received_qty - it.invoiced_qty}`}>
            <InputNumber min={0} max={it.received_qty - it.invoiced_qty} />
          </Form.Item>
        ))}
      </Form>
    </Modal>
  )
}
