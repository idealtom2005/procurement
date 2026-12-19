import { Button, Card, Form, Input, Modal, Select, Space, Table } from 'antd'
import { useEffect, useState } from 'react'
import { api, success, type Page } from '../../api'
import { useAuth } from '../../auth'
import { StatusTag } from '../../components'
import { LEVEL_NAME, ROLE_NAME, type Role, type Supplier, type User } from '../../types'

const USER_STATUS: Record<number, [string, string]> = { 1: ['启用', 'success'], 2: ['停用', 'default'] }
const roleOpts = (Object.keys(ROLE_NAME) as Role[]).map((r) => ({ value: r, label: ROLE_NAME[r] }))
const levelOpts = [0, 1, 2, 3].map((l) => ({ value: l, label: l ? LEVEL_NAME[l] : '无' }))

// 用户管理（管理员）：列表、新建、改角色和审批级别、启用停用。不能改自己。
export default function Users() {
  const { user: me } = useAuth()
  const [q, setQ] = useState('')
  const [page, setPage] = useState(1)
  const [data, setData] = useState<Page<User>>()
  const [editing, setEditing] = useState<Partial<User> | null>(null)
  const load = () => api<Page<User>>('GET', `/users?page=${page}&size=10&q=${encodeURIComponent(q)}`).then(setData)
  useEffect(() => {
    load()
  }, [page, q])

  return (
    <Card title="用户管理" extra={
      <Space>
        <Input.Search placeholder="用户名或姓名" allowClear onSearch={(v) => { setQ(v); setPage(1) }} style={{ width: 200 }} />
        <Button type="primary" onClick={() => setEditing({ role: 'requester', approval_level: 0 })}>新建用户</Button>
      </Space>
    }>
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        pagination={{ current: page, pageSize: 10, total: data?.total, onChange: setPage, showTotal: (t) => `共 ${t} 人` }}
        columns={[
          { title: '用户名', dataIndex: 'username' },
          { title: '姓名', dataIndex: 'real_name' },
          { title: '角色', dataIndex: 'role', render: (v: Role) => ROLE_NAME[v] },
          { title: '审批级别', dataIndex: 'approval_level', render: (v) => LEVEL_NAME[v] ?? '-' },
          { title: '所属供应商', dataIndex: 'supplier_name', render: (v) => v || '-' },
          { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={USER_STATUS} value={v} /> },
          { title: '操作', className: 'act', render: (_, u) => u.id !== me!.id && <Button size="small" type="link" onClick={() => setEditing(u)}>修改</Button> },
        ]} />
      {editing && <UserModal value={editing} onClose={() => setEditing(null)} onDone={() => { setEditing(null); load() }} />}
    </Card>
  )
}

function UserModal({ value, onClose, onDone }: { value: Partial<User>; onClose: () => void; onDone: () => void }) {
  const [form] = Form.useForm()
  const role = Form.useWatch('role', form)
  const [sups, setSups] = useState<Supplier[]>([])
  useEffect(() => {
    api<Page<Supplier>>('GET', '/suppliers?status=2&size=100').then((r) => setSups(r.list))
  }, [])
  const ok = async () => {
    const v = await form.validateFields()
    const level = v.role === 'approver' ? v.approval_level : 0
    const supplier_id = v.role === 'supplier' ? v.supplier_id : undefined // 供应商账号要绑定一家供应商
    if (value.id) await api('PATCH', `/users/${value.id}`, { role: v.role, approval_level: level, status: v.status, supplier_id })
    else await api('POST', '/users', { ...v, approval_level: level, supplier_id })
    success(value.id ? '用户已修改' : '用户已新建')
    onDone()
  }
  return (
    <Modal open title={value.id ? `修改 ${value.real_name}` : '新建用户'} onOk={ok} onCancel={onClose}>
      <Form form={form} layout="vertical" initialValues={value}>
        {!value.id && <>
          <Form.Item name="username" label="用户名" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="real_name" label="姓名" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="password" label="初始密码（至少 8 位）" rules={[{ required: true, min: 8 }]}><Input.Password /></Form.Item>
        </>}
        <Form.Item name="role" label="角色" rules={[{ required: true }]}><Select options={roleOpts} /></Form.Item>
        {role === 'supplier' && <Form.Item name="supplier_id" label="所属供应商（只列启用的）" rules={[{ required: true }]}>
          <Select options={sups.map((s) => ({ value: s.id, label: `${s.code} ${s.name}` }))} /></Form.Item>}
        {role === 'approver' && <Form.Item name="approval_level" label="审批级别" rules={[{ required: true, type: 'number', min: 1 }]}><Select options={levelOpts.slice(1)} /></Form.Item>}
        {value.id && <Form.Item name="status" label="状态"><Select options={[{ value: 1, label: '启用' }, { value: 2, label: '停用' }]} /></Form.Item>}
      </Form>
    </Modal>
  )
}
