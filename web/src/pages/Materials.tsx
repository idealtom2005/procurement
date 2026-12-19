import { Button, Card, Form, Input, InputNumber, Modal, Space, Table } from 'antd'
import { useEffect, useState } from 'react'
import { api, success, type Page } from '../api'
import { useAuth } from '../auth'
import { StatusTag } from '../components'
import PriceHistory from './PriceHistory'
import { money, type Material } from '../types'

const MAT_STATUS: Record<number, [string, string]> = { 1: ['启用', 'success'], 2: ['停用', 'default'] }

// 物料：带关键字走 ES 搜索（同义词、分词，只搜启用的）；不带关键字列出全部（含停用的）。
// 新建、启停只改 MySQL，同一个事务里写一条 material.changed 消息，Kafka 消费者再同步到 ES。
export default function Materials() {
  const { can } = useAuth()
  const [q, setQ] = useState('')
  const [page, setPage] = useState(1)
  const [data, setData] = useState<Page<Material>>()
  const [creating, setCreating] = useState(false)
  const [history, setHistory] = useState<Material>()
  const load = () => api<Page<Material>>('GET', `/materials?page=${page}&size=10&q=${encodeURIComponent(q)}`).then(setData)
  useEffect(() => {
    load()
  }, [page, q])

  const setSt = async (m: Material, to: number) => {
    await api('PATCH', `/materials/${m.id}/status`, { status: to })
    success(`${m.name} 已${to === 1 ? '启用' : '停用'}`)
    load()
  }
  return (
    <Card title="物料" extra={
      <Space>
        <Input.Search placeholder="搜物料，如：显示屏 27寸" allowClear onSearch={(v) => { setQ(v.trim()); setPage(1) }} style={{ width: 260 }} />
        {can('material:write') && <Button type="primary" onClick={() => setCreating(true)}>新建物料</Button>}
      </Space>
    }>
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        pagination={{ current: page, pageSize: 10, total: data?.total, onChange: setPage, showTotal: (t) => `共 ${t} 条` }}
        columns={[
          { title: '编码', dataIndex: 'code' },
          { title: '名称', dataIndex: 'name' },
          { title: '规格', dataIndex: 'spec' },
          { title: '分类', dataIndex: 'category' },
          { title: '参考价', dataIndex: 'ref_price', align: 'right', render: (v, r) => `${money(v)}/${r.unit}` },
          { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={MAT_STATUS} value={v} /> },
          {
            title: '操作', className: 'act', render: (_, m) => (
              <Space>
                <Button size="small" type="link" onClick={() => setHistory(m)}>报价和历史价</Button>
                {can('material:write') && (m.status === 1
                  ? <Button size="small" onClick={() => setSt(m, 2)}>停用</Button>
                  : <Button size="small" onClick={() => setSt(m, 1)}>启用</Button>)}
              </Space>
            ),
          },
        ]} />
      {creating && <CreateModal onClose={() => setCreating(false)} onDone={() => { setCreating(false); setQ(''); load() }} />}
      {history && <PriceHistory materialID={history.id} name={history.name} onClose={() => setHistory(undefined)} />}
    </Card>
  )
}

function CreateModal({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const [form] = Form.useForm()
  const ok = async () => {
    const v = await form.validateFields()
    await api('POST', '/materials', { ...v, ref_price: String(v.ref_price ?? 0) })
    success('物料已新建')
    onDone()
  }
  return (
    <Modal open title="新建物料" onOk={ok} onCancel={onClose}>
      <Form form={form} layout="vertical">
        <Form.Item name="code" label="编码" rules={[{ required: true }]}><Input placeholder="如 M100" /></Form.Item>
        <Form.Item name="name" label="名称" rules={[{ required: true }]}><Input /></Form.Item>
        <Form.Item name="spec" label="规格"><Input /></Form.Item>
        <Space>
          <Form.Item name="unit" label="单位" rules={[{ required: true }]}><Input style={{ width: 100 }} /></Form.Item>
          <Form.Item name="category" label="分类"><Input /></Form.Item>
          <Form.Item name="ref_price" label="参考价"><InputNumber min={0} precision={2} /></Form.Item>
        </Space>
      </Form>
    </Modal>
  )
}
