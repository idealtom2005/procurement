import { Button, Card, Descriptions, Input, Modal, Result, Space, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, success } from '../api'
import { useAuth } from '../auth'
import { Pill, ReceiveTable, StatusTag } from '../components'
import { NextStep, prStep } from '../nextStep'
import { APPROVAL_STATUS, LEVEL_NAME, PO_STATUS, PR_STATUS, fmtTime, money, type PR } from '../types'

export default function PRDetail() {
  const { id } = useParams()
  const { user, can } = useAuth()
  const nav = useNavigate()
  const [pr, setPR] = useState<PR>()
  const [comment, setComment] = useState('')
  const [error, setError] = useState('')
  const load = () => api<PR>('GET', `/purchase-requests/${id}`).then(setPR).catch((e) => setError(e.message))
  useEffect(() => {
    setPR(undefined)
    setError('')
    load()
  }, [id])
  // 查不到（不存在或没权限看，后端都返回 404）时说清楚，不能一直转骨架屏
  if (!pr && error) return <Card><Result status="warning" title={error} extra={<Button onClick={() => nav('/purchase-requests')}>返回申请列表</Button>} /></Card>
  if (!pr) return <Card loading />

  // 每个按钮就是一个 POST /purchase-requests/:id/动作，成功后重新拉详情
  const act = async (action: string, body?: unknown) => {
    await api('POST', `/purchase-requests/${id}/${action}`, body)
    success({
      submit: '已提交审批', cancel: '申请已撤回', reject: '已驳回，申请人可以修改后重新提交',
      approve: pr.approvals?.some((a) => a.step_no > pr.current_step) ? '已通过，转给下一级审批' : '已通过，申请已批准',
    }[action] ?? '操作成功')
    setComment('')
    load()
  }
  const mine = pr.requester_id === user!.id
  const showReceive = mine && can('receipt:confirm') && !!pr.orders?.some((o) => o.status !== 0) // 已经下单了就显示收货区
  const seesOrders = can('po:read') && !can('receipt:confirm') // 采购员、管理员、财务
  const step = pr.approvals?.find((a) => a.step_no === pr.current_step)
  const myTurn = can('pr:approve') && pr.status === 2 && step?.status === 1 && step.required_level === user!.approval_level

  return (
    <Space orientation="vertical" style={{ width: '100%' }} size="middle">
      <Card title={`采购申请 ${pr.pr_no}`} extra={
        <Space>
          {mine && (pr.status === 1 || pr.status === 4) && <Button onClick={() => nav(`/purchase-requests/${id}/edit`)}>修改</Button>}
          {mine && pr.status === 1 && <Button type="primary" onClick={() => act('submit')}>提交审批</Button>}
          {mine && (pr.status === 1 || pr.status === 2) && (
            <Button danger onClick={() => Modal.confirm({ title: '确定撤回这张申请？', onOk: () => act('cancel') })}>撤回</Button>
          )}
        </Space>
      }>
        <NextStep step={prStep(pr, { id: user!.id, level: user!.approval_level, can })} />
        <Descriptions column={3} items={[
          { label: '标题', children: pr.title },
          { label: '申请人', children: pr.requester_name },
          { label: '状态', children: <StatusTag map={PR_STATUS} value={pr.status} /> },
          { label: '总金额', children: money(pr.total_amount) },
          { label: '创建时间', children: fmtTime(pr.created_at) },
          { label: '原因', children: pr.reason || '-' },
        ]} />
        <Table rowKey="id" size="small" pagination={false} dataSource={pr.items} columns={[
          { title: '物料', dataIndex: 'material_name' },
          { title: '数量', dataIndex: 'quantity', align: 'right' },
          { title: '预估单价（报价均价）', dataIndex: 'est_price', align: 'right', render: money },
          { title: '金额', dataIndex: 'amount', align: 'right', render: money },
          ...(pr.orders?.length ? [
            { title: '已下单', dataIndex: 'ordered_qty', align: 'right' as const },
            { title: '供应商已发', dataIndex: 'shipped_qty', align: 'right' as const },
            { title: '已收', dataIndex: 'received_qty', align: 'right' as const, render: (v: number, r: { shipped_qty: number }) =>
              (r.shipped_qty > v ? <>{v} <Pill color="orange">可收 {r.shipped_qty - v}</Pill></> : v) },
          ] : []),
        ]} />
      </Card>

      {pr.orders?.length ? (
        <Card title={`订单（按供应商拆成 ${pr.orders.length} 张）`} size="small">
          <Table rowKey="id" size="small" pagination={false} dataSource={pr.orders} columns={[
            // 申请人看不到供应商，也不进订单页：收货就在这里按物料收
            { title: '订单号', dataIndex: 'po_no', render: (v, r) => (seesOrders ? <Link to={`/purchase-orders/${r.id}`}>{v}</Link> : v) },
            ...(seesOrders ? [{ title: '供应商', dataIndex: 'supplier_name' }] : []),
            { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={PO_STATUS} value={v} /> },
            { title: '采购员', dataIndex: 'buyer_name', render: (v) => v || '（还没下单）' },
          ]} />
        </Card>
      ) : null}
      {showReceive && (
        <Card title="收货（按物料）" size="small">
          <ReceiveTable key={pr.items!.map((it) => it.received_qty).join(',')}
            rows={pr.items!.filter((it) => it.ordered_qty > 0).map((it) => ({ ...it, pr_id: pr.id, quantity: it.ordered_qty }))}
            onDone={load} />
        </Card>
      )}

      <Card title="审批记录" size="small">
        <Table rowKey="id" size="small" pagination={false} dataSource={pr.approvals} locale={{ emptyText: '还没提交' }} columns={[
          { title: '步骤', dataIndex: 'step_no' },
          { title: '要求级别', dataIndex: 'required_level', render: (v) => LEVEL_NAME[v] },
          { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={APPROVAL_STATUS} value={v} /> },
          { title: '审批人', dataIndex: 'approver_name' },
          { title: '意见', className: 'wrap', dataIndex: 'comment' },
          { title: '时间', dataIndex: 'acted_at', render: fmtTime },
        ]} />
        {myTurn && (
          <Space style={{ marginTop: 12 }}>
            <Input placeholder="审批意见（驳回必填）" value={comment} onChange={(e) => setComment(e.target.value)} style={{ width: 360 }} />
            <Button type="primary" onClick={() => act('approve', { comment })}>通过</Button>
            <Button danger onClick={() => act('reject', { comment })}>驳回</Button>
          </Space>
        )}
      </Card>
    </Space>
  )
}

