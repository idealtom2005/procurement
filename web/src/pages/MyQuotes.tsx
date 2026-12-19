import { Button, Card, Form, InputNumber, Modal, Select, Space, Table } from 'antd'
import { useEffect, useRef, useState } from 'react'
import { api, success, type Page } from '../api'
import { StatusTag } from '../components'
import { fmtTime, money, type Material, type Quote } from '../types'

const QUOTE_STATUS: Record<number, [string, string]> = { 1: ['有效', 'success'], 2: ['已下架', 'default'] }

// 供应商的"我的报价"：从公司物料库选物料、填价格（同一个物料再报一次就是改价），可以下架。
// 只看得到自己家的报价；后端按账号绑定的供应商过滤，别家的 id 也改不了。
export default function MyQuotes() {
  const [page, setPage] = useState(1)
  const [data, setData] = useState<Page<Quote>>()
  const [editing, setEditing] = useState<Partial<Quote> | null>(null)
  const load = () => api<Page<Quote>>('GET', `/supplier-quotes?page=${page}&size=10`).then(setData)
  useEffect(() => {
    load()
  }, [page])
  const setSt = async (q: Quote, to: number) => {
    await api('PATCH', `/supplier-quotes/${q.id}/status`, { status: to })
    success(`${q.material_name} 的报价已${to === 1 ? '上架' : '下架'}`)
    load()
  }
  return (
    <Card title="我的报价" extra={<Button type="primary" onClick={() => setEditing({})}>新增报价</Button>}>
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        pagination={{ current: page, pageSize: 10, total: data?.total, onChange: setPage, showTotal: (t) => `共 ${t} 条` }}
        columns={[
          { title: '物料', dataIndex: 'material_name', render: (v, r) => `${v} ${r.material_spec ?? ''}` },
          { title: '报价', dataIndex: 'price', align: 'right', render: (v, r) => `${money(v)}/${r.material_unit ?? ''}` },
          { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={QUOTE_STATUS} value={v} /> },
          { title: '更新时间', dataIndex: 'updated_at', render: fmtTime },
          {
            title: '操作', className: 'act', render: (_, q) => (
              <Space>
                <Button size="small" type="link" onClick={() => setEditing(q)}>改价</Button>
                {q.status === 1 ? <Button size="small" onClick={() => setSt(q, 2)}>下架</Button> : <Button size="small" onClick={() => setSt(q, 1)}>上架</Button>}
              </Space>
            ),
          },
        ]} />
      {editing && <QuoteModal value={editing} onClose={() => setEditing(null)} onDone={() => { setEditing(null); load() }} />}
    </Card>
  )
}

function QuoteModal({ value, onClose, onDone }: { value: Partial<Quote>; onClose: () => void; onDone: () => void }) {
  const [form] = Form.useForm()
  const [opts, setOpts] = useState<{ value: number; label: string }[]>(
    value.material_id ? [{ value: value.material_id, label: `${value.material_name} ${value.material_spec ?? ''}` }] : [])
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const search = (q: string) => { // 和新建申请一样：停止输入 300ms 再搜
    clearTimeout(timer.current)
    if (!q.trim()) return
    timer.current = setTimeout(async () => {
      const r = await api<Page<Material>>('GET', `/materials?q=${encodeURIComponent(q.trim())}&size=20`)
      setOpts(r.list.map((m) => ({ value: m.id, label: `${m.code} ${m.name} ${m.spec}（${m.unit}）` })))
    }, 300)
  }
  const ok = async () => {
    const v = await form.validateFields()
    await api('POST', '/supplier-quotes', { material_id: v.material_id, price: String(v.price) })
    success('报价已保存')
    onDone()
  }
  return (
    <Modal open title={value.id ? '改价' : '新增报价（从公司物料库里选）'} onOk={ok} onCancel={onClose}>
      <Form form={form} layout="vertical" initialValues={{ material_id: value.material_id, price: value.price ? Number(value.price) : undefined }}>
        <Form.Item name="material_id" label="物料" rules={[{ required: true }]}>
          <Select showSearch={{ filterOption: false, onSearch: search }} options={opts} disabled={!!value.id} placeholder="输入关键字搜物料" />
        </Form.Item>
        <Form.Item name="price" label="单价" rules={[{ required: true }]}>
          <InputNumber min={0.01} precision={2} style={{ width: 200 }} />
        </Form.Item>
      </Form>
    </Modal>
  )
}
