import { Button, Card, Form, Input, Modal, Select, Space, Table } from 'antd'
import { useEffect, useState } from 'react'
import { api, success, type Page } from '../api'
import { useAuth } from '../auth'
import { StatusTag } from '../components'
import { SUPPLIER_STATUS, fmtTime, type Supplier } from '../types'

// 供应商：采购员引入（待审核）→ 管理员准入审核（通过 = 启用 / 驳回）→ 启用的才能下单；管理员可以停用、重新启用。
// reviewMode 是管理后台的"供应商准入审核"菜单：默认只看待审核的。
export default function Suppliers({ reviewMode }: { reviewMode?: boolean }) {
  const { can } = useAuth()
  const internal = can('supplier:create') || can('supplier:review') // 采购员、管理员
  const [status, setStatus] = useState<number>(reviewMode ? 1 : 0)
  const [q, setQ] = useState('')
  const [page, setPage] = useState(1)
  const [data, setData] = useState<Page<Supplier>>()
  const [editing, setEditing] = useState<Partial<Supplier> | null>(null)
  const load = () => api<Page<Supplier>>('GET', `/suppliers?page=${page}&size=10&status=${status}&q=${encodeURIComponent(q)}`).then(setData)
  useEffect(() => {
    load()
  }, [page, status, q])

  const review = (s: Supplier, pass: boolean) => {
    let note = ''
    Modal.confirm({
      title: `${pass ? '通过' : '驳回'}「${s.name}」的准入`,
      content: <Input.TextArea placeholder={pass ? '审核意见（可不填）' : '驳回原因（必填）'} onChange={(e) => (note = e.target.value)} />,
      onOk: async () => {
        await api('POST', `/suppliers/${s.id}/${pass ? 'approve' : 'reject'}`, { comment: note })
        success(pass ? `${s.name} 已通过准入` : `${s.name} 已驳回`)
        load()
      },
    })
  }
  const setSt = async (s: Supplier, to: number) => {
    await api('PATCH', `/suppliers/${s.id}/status`, { status: to })
    success(`${s.name} 已${to === 2 ? '启用' : '停用'}`)
    load()
  }

  return (
    <Card title={reviewMode ? '供应商准入审核' : '供应商'} extra={
      <Space>
        <Input.Search placeholder="按名称搜" allowClear onSearch={(v) => { setQ(v); setPage(1) }} style={{ width: 200 }} />
        <Select value={status} onChange={(v) => { setStatus(v); setPage(1) }} style={{ width: 110 }}
          options={[{ value: 0, label: '全部状态' }, ...[1, 2, 3, 4].map((s) => ({ value: s, label: SUPPLIER_STATUS[s][0] }))]} />
        {can('supplier:create') && <Button type="primary" onClick={() => setEditing({})}>引入供应商</Button>}
      </Space>
    }>
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        pagination={{ current: page, pageSize: 10, total: data?.total, onChange: setPage }}
        columns={[
          { title: '编码', dataIndex: 'code' },
          { title: '名称', dataIndex: 'name' },
          { title: '联系人', dataIndex: 'contact_name', render: (v, r) => `${v} ${r.contact_phone}` },
          { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={SUPPLIER_STATUS} value={v} /> },
          // 引入人、审核人、审核意见是内部流程信息，只给采购员和管理员看。
          // 注意：这里只是页面不显示，接口照样返回这些字段（后端按角色去掉字段还没做，见 PROGRESS 待改的设计）
          ...(internal ? [
            { title: '引入人', dataIndex: 'created_by_name' },
            { title: '审核人', dataIndex: 'reviewed_by_name' },
            { title: '审核意见', className: 'wrap', dataIndex: 'review_note' },
          ] : []),
          { title: '引入时间', dataIndex: 'created_at', render: fmtTime },
          {
            title: '操作', className: 'act', render: (_, s) => (
              <Space>
                {can('supplier:review') && s.status === 1 && <><Button size="small" type="primary" onClick={() => review(s, true)}>通过</Button>
                  <Button size="small" danger onClick={() => review(s, false)}>驳回</Button></>}
                {can('supplier:review') && s.status === 2 && <Button size="small" onClick={() => setSt(s, 4)}>停用</Button>}
                {can('supplier:review') && s.status === 4 && <Button size="small" onClick={() => setSt(s, 2)}>重新启用</Button>}
                {can('supplier:create') && <Button size="small" type="link" onClick={() => setEditing(s)}>修改</Button>}
              </Space>
            ),
          },
        ]} />
      {editing && <SupplierModal value={editing} onClose={() => setEditing(null)} onDone={() => { setEditing(null); load() }} />}
    </Card>
  )
}

function SupplierModal({ value, onClose, onDone }: { value: Partial<Supplier>; onClose: () => void; onDone: () => void }) {
  const [form] = Form.useForm()
  const ok = async () => {
    const v = await form.validateFields()
    if (value.id) await api('PUT', `/suppliers/${value.id}`, v)
    else await api('POST', '/suppliers', v)
    success(value.id ? '供应商已修改' : '已引入，等管理员审核')
    onDone()
  }
  return (
    <Modal open title={value.id ? '修改供应商' : '引入供应商（提交后等管理员审核）'} onOk={ok} onCancel={onClose}>
      <Form form={form} layout="vertical" initialValues={value}>
        {!value.id && <Form.Item name="code" label="编码" rules={[{ required: true }]}><Input placeholder="如 S003" /></Form.Item>}
        <Form.Item name="name" label="名称" rules={[{ required: true }]}><Input /></Form.Item>
        <Form.Item name="contact_name" label="联系人"><Input /></Form.Item>
        <Form.Item name="contact_phone" label="电话"><Input /></Form.Item>
      </Form>
    </Modal>
  )
}
