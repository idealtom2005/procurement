import { Button, Card, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api, type Page } from '../api'
import { useAuth } from '../auth'
import { StatusTag } from '../components'
import { PR_STATUS, fmtTime, money, type PR } from '../types'

// 申请列表：后端按角色过滤（申请人只看到自己的、审批人看流转到自己级别的、采购员看已批准的、管理员看全部）
export default function PRList() {
  const { can } = useAuth()
  const nav = useNavigate()
  const [data, setData] = useState<Page<PR>>()
  const [page, setPage] = useState(1)
  useEffect(() => {
    api<Page<PR>>('GET', `/purchase-requests?page=${page}&size=10`).then(setData)
  }, [page])
  return (
    <Card title="采购申请" extra={can('pr:create') && <Button type="primary" onClick={() => nav('/purchase-requests/new')}>新建申请</Button>}>
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        pagination={{ current: page, pageSize: 10, total: data?.total, onChange: setPage, showTotal: (t) => `共 ${t} 条` }}
        columns={[
          { title: '单号', dataIndex: 'pr_no', render: (v, r) => <Link to={`/purchase-requests/${r.id}`}>{v}</Link> },
          { title: '标题', dataIndex: 'title' },
          { title: '申请人', dataIndex: 'requester_name' },
          { title: '金额', dataIndex: 'total_amount', align: 'right', render: money },
          { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={PR_STATUS} value={v} /> },
          { title: '创建时间', dataIndex: 'created_at', render: fmtTime },
        ]} />
    </Card>
  )
}
