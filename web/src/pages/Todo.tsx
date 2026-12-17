import { Card, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api'
import { fmtTime, money, type PR } from '../types'

// 待我审批：后端按我的审批级别查"待审批"的步骤（走 approval_record 的 idx_level_status）
export default function Todo() {
  const [list, setList] = useState<PR[]>()
  useEffect(() => {
    api<{ list: PR[] }>('GET', '/approvals/todo').then((r) => setList(r.list.reverse())) // 后端按 id 从旧到新，页面上最新的放前面
  }, [])
  return (
    <Card title="待我审批">
      <Table rowKey="id" dataSource={list} loading={!list} pagination={{ pageSize: 10, showTotal: (t) => `共 ${t} 条` }} columns={[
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
