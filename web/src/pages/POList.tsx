import { Card, Segmented, Table } from 'antd'
import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type Page } from '../api'
import { StatusTag } from '../components'
import { PO_STATUS, fmtTime, money, type PO } from '../types'

// 订单列表，两个菜单共用：
//   待下单（fixedStatus=0）：申请批准后 Kafka 消费者生成的，等采购员比价下单
//   订单：全部，可按状态筛（采购员、管理员、财务）
export default function POList({ fixedStatus, title }: { fixedStatus?: number; title: string }) {
  const [status, setStatus] = useState<number | 'all'>(fixedStatus ?? 'all')
  const [data, setData] = useState<Page<PO>>()
  const [page, setPage] = useState(1)

  useEffect(() => {
    setData(undefined)
    const q = status === 'all' ? '' : `&status=${status}`
    api<Page<PO>>('GET', `/purchase-orders?page=${page}&size=10${q}`).then(setData)
  }, [status, page])

  return (
    <Card title={title} extra={fixedStatus === undefined && (
      <Segmented value={String(status)} onChange={(v) => { setStatus(v === 'all' ? 'all' : Number(v)); setPage(1) }}
        options={[{ label: '全部', value: 'all' }, ...[0, 1, 2, 3, 4].map((s) => ({ label: PO_STATUS[s][0], value: String(s) }))]} />
    )}>
      <Table rowKey="id" dataSource={data?.list} loading={!data}
        pagination={{ current: page, pageSize: 10, total: data?.total, onChange: setPage, showTotal: (t) => `共 ${t} 条` }}
        columns={[
          { title: '订单号', dataIndex: 'po_no', render: (v, r) => <Link to={`/purchase-orders/${r.id}`}>{v}</Link> },
          { title: '申请', dataIndex: 'pr_title', render: (v, r) => <Link to={`/purchase-requests/${r.pr_id}`}>{v || r.pr_no}</Link> },
          { title: '供应商', dataIndex: 'supplier_name', render: (v) => v || '（待选）' },
          { title: '金额', dataIndex: 'total_amount', align: 'right', render: (v, r) => (r.status === 0 ? '-' : money(v)) },
          { title: '状态', dataIndex: 'status', render: (v) => <StatusTag map={PO_STATUS} value={v} /> },
          { title: '创建时间', dataIndex: 'created_at', render: fmtTime },
        ]} />
    </Card>
  )
}
