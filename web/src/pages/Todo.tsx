import { Card, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type Page } from '../api'
import { StatusTag, usePaging } from '../components'
import { APPROVAL_STATUS, PR_STATUS, fmtTime, money, type PR } from '../types'

// 待我审批：后端按我的审批级别查"待审批"的步骤（走 approval_record 的 idx_level_status），新的在前
export default function Todo() {
  const [data, setData] = useState<Page<PR>>()
  const pg = usePaging(data?.total)
  useEffect(() => {
    api<Page<PR>>('GET', `/approvals/todo?page=${pg.page}&size=${pg.size}`).then(setData)
  }, [pg.page, pg.size])
  return (
    <Card title="待我审批">
      <Table rowKey="id" dataSource={data?.list} loading={!data} pagination={pg.props} columns={[
        { title: '单号', dataIndex: 'pr_no', render: (v, r) => <Link to={`/purchase-requests/${r.id}`}>{v}</Link> },
        { title: '标题', dataIndex: 'title' },
        { title: '申请人', dataIndex: 'requester_name' },
        { title: '金额', dataIndex: 'total_amount', align: 'right', render: money },
        { title: '第几步', dataIndex: 'current_step' },
        { title: '创建时间', dataIndex: 'created_at', render: fmtTime },
      ]} />
    </Card>
  )
}

type DoneRow = {
  record_id: number; id: number; pr_no: string; title: string; requester_name: string; total_amount: string; status: number
  result: number; comment: string; acted_at: string
}

// 我已审批：我本人点过通过或驳回的，最近审的在前
export function Done() {
  const [data, setData] = useState<Page<DoneRow>>()
  const pg = usePaging(data?.total)
  useEffect(() => {
    api<Page<DoneRow>>('GET', `/approvals/done?page=${pg.page}&size=${pg.size}`).then(setData)
  }, [pg.page, pg.size])
  return (
    <Card title="我已审批">
      <Table rowKey="record_id" dataSource={data?.list} loading={!data} pagination={pg.props} locale={{ emptyText: '还没审批过' }} columns={[
        { title: '单号', dataIndex: 'pr_no', render: (v, r) => <Link to={`/purchase-requests/${r.id}`}>{v}</Link> },
        { title: '标题', dataIndex: 'title' },
        { title: '申请人', dataIndex: 'requester_name' },
        { title: '金额', dataIndex: 'total_amount', align: 'right', render: money },
        { title: '我的审批', dataIndex: 'result', render: (v) => <StatusTag map={APPROVAL_STATUS} value={v} /> },
        { title: '我的意见', dataIndex: 'comment', className: 'wrap', render: (v) => v || '-' },
        { title: '审批时间', dataIndex: 'acted_at', render: fmtTime },
        { title: '申请现在', dataIndex: 'status', render: (v) => <StatusTag map={PR_STATUS} value={v} /> },
      ]} />
    </Card>
  )
}
