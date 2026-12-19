import { Descriptions, Modal, Table, Typography } from 'antd'
import { useEffect, useState } from 'react'
import { api } from '../api'
import { useAuth } from '../auth'
import { Pill, SHORT_PAGES } from '../components'
import { fmtTime, money, type MaterialQuotes } from '../types'

type Point = { po_no?: string; supplier_name?: string; unit_price: string; quantity: number; created_at: string }

// 某个物料的报价和历史成交价。
//   采购员、管理员、财务：各家报价（最低的标出来）+ 历史成交价（成交给了谁）
//   申请人、审批人：只有报价均价和历史成交价格，看不到供应商（后端就没返回）
export default function PriceHistory({ materialID, name, onClose }: { materialID: number; name: string; onClose: () => void }) {
  const { user } = useAuth()
  const [quotes, setQuotes] = useState<MaterialQuotes>()
  const [list, setList] = useState<Point[]>()
  useEffect(() => {
    // 请求失败（比如后端正在重启、网关返回 502）也要结束加载：错误提示 api() 已经弹了，这里显示成空的，不能一直转圈
    api<MaterialQuotes>('GET', `/materials/${materialID}/quotes`).then(setQuotes, () => setQuotes({ avg_price: null, quote_count: 0 }))
    api<{ list: Point[] }>('GET', `/materials/${materialID}/price-history`).then((r) => setList(r.list ?? []), () => setList([])) // null 也当空列表
  }, [materialID])
  const seesSuppliers = ['buyer', 'admin', 'finance'].includes(user!.role)
  return (
    <Modal open title={`${name} 报价和历史成交价`} footer={null} onCancel={onClose} width={680}>
      <Descriptions size="small" column={3} items={[
        { label: '报价均价', children: quotes?.avg_price ? money(quotes.avg_price) : '暂无报价' },
        { label: '报价家数', children: quotes?.quote_count ?? '-' },
        ...(seesSuppliers ? [{ label: '历史最低成交价', children: quotes?.hist_min_price ? money(quotes.hist_min_price) : '还没成交过' }] : []),
      ]} />
      {seesSuppliers && (
        <>
          <Typography.Title level={5}>各家报价</Typography.Title>
          <Table rowKey="id" size="small" pagination={false} dataSource={quotes?.quotes} loading={!quotes} locale={{ emptyText: '没有启用供应商的有效报价' }} columns={[
            { title: '供应商', dataIndex: 'supplier_name', render: (v, r) => <>{v} {r.price === quotes?.min_price && <Pill color="green">最低</Pill>}</> },
            { title: '报价', dataIndex: 'price', align: 'right', render: money },
            { title: '更新时间', dataIndex: 'updated_at', render: fmtTime },
          ]} />
        </>
      )}
      <Typography.Title level={5} style={{ marginTop: 16 }}>历史成交价（最近 20 次）</Typography.Title>
      <Table rowKey={(r, i) => `${r.created_at}-${i}`} size="small" loading={!list} dataSource={list} pagination={SHORT_PAGES} locale={{ emptyText: '还没有成交记录' }} columns={[
        ...(seesSuppliers ? [{ title: '订单号', dataIndex: 'po_no' }, { title: '供应商', dataIndex: 'supplier_name' }] : []),
        { title: '单价', dataIndex: 'unit_price', align: 'right' as const, render: money },
        { title: '数量', dataIndex: 'quantity', align: 'right' as const },
        { title: '时间', dataIndex: 'created_at', render: fmtTime },
      ]} />
    </Modal>
  )
}
