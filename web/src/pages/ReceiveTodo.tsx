import { Card, Typography } from 'antd'
import { useEffect, useState } from 'react'
import { api, type Page } from '../api'
import { ReceiveTable, usePaging, type ReceiveRow } from '../components'

// 待我收货（6-1）：我所有申请里还没收完的物料，不用一张张申请去找。现在就能收的排在最前面
export default function ReceiveTodo() {
  // version 每拿到一次数据加 1，当表格的 key：重建表格，"本次收"回到新的默认值
  const [data, setData] = useState<Page<ReceiveRow> & { version: number }>()
  const pg = usePaging(data?.total, '条', 28) // 28：上面那行说明多占的高度
  const load = () => api<Page<ReceiveRow>>('GET', `/receipts/todo?page=${pg.page}&size=${pg.size}`)
    .then((r) => setData((old) => ({ ...r, version: (old?.version ?? 0) + 1 })), () => setData((old) => old ?? { list: [], total: 0, page: 1, size: 10, version: 0 }))
  useEffect(() => {
    load()
  }, [pg.page, pg.size])
  return (
    <Card title="待我收货" loading={!data}>
      <Typography.Paragraph type="secondary">
        每个物料：供应商发了多少、你收了多少、还有多少待收。只能收到已发的数量；货分成几张订单、哪家送的不用管。
      </Typography.Paragraph>
      {data && <ReceiveTable key={data.version} rows={data.list} showPR onDone={load} pagination={pg.props} />}
    </Card>
  )
}
