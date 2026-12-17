import { Card, Typography } from 'antd'
import { useEffect, useState } from 'react'
import { api } from '../api'
import { ReceiveTable, type ReceiveRow } from '../components'

// 待我收货（6-1）：我所有申请里还没收完的物料，一张表收完，不用一张张申请去找
export default function ReceiveTodo() {
  const [rows, setRows] = useState<ReceiveRow[]>()
  const [version, setVersion] = useState(0) // 收货成功后加 1：重新拉数据、重建表格（输入框回到新的默认值）
  useEffect(() => {
    setRows(undefined)
    api<{ list: ReceiveRow[] }>('GET', '/receipts/todo').then((r) => setRows(r.list ?? []), () => setRows([]))
  }, [version])
  return (
    <Card title="待我收货" loading={!rows}>
      <Typography.Paragraph type="secondary">
        每个物料：供应商发了多少、你收了多少、还有多少待收。只能收到已发的数量；货分成几张订单、哪家送的不用管。
      </Typography.Paragraph>
      {rows && <ReceiveTable key={version} rows={rows} showPR onDone={() => setVersion((v) => v + 1)} />}
    </Card>
  )
}
