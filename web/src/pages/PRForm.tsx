import { DeleteOutlined } from '@ant-design/icons'
import { Button, Card, Form, Input, InputNumber, Select, Typography } from 'antd'
import { useEffect, useRef, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { api, success, type Page } from '../api'
import { money, type Material, type MaterialQuotes, type PR } from '../types'

const lineAmount = (it?: { quantity?: number; est_price?: number }) => (it?.quantity ?? 0) * (it?.est_price ?? 0)
// 和后端 levelsFor 一样的规则：≤1 万审 1 级，≤5 万审 2 级，更多审 3 级
const levelsHint = (t: number) => (t <= 10000 ? '审 1 级：部门经理' : t <= 50000 ? '审 2 级：部门经理 → 财务总监' : '审 3 级：部门经理 → 财务总监 → 总经理')


// 新建和修改共用：有 :id 就是修改（PUT，只能改草稿或被驳回的，改完回到草稿）
export default function PRForm() {
  const { id } = useParams()
  const nav = useNavigate()
  const [form] = Form.useForm()
  // 下拉选项每一行各管各的：results[行] = 这一行最近一次搜索的结果（物料 id），labels = 物料 id → 显示的名字
  const [results, setResults] = useState<Record<number, number[]>>({})
  const [labels, setLabels] = useState<Record<number, string>>({})
  const [busy, setBusy] = useState(false)
  // 实时算小计和总额：useWatch 盯着表单里的 items，数量、单价一改就重新渲染。后端保存时会再算一遍，以后端为准
  const items = Form.useWatch('items', form) as { quantity?: number; est_price?: number }[] | undefined
  const total = (items ?? []).reduce((sum, it) => sum + lineAmount(it), 0)

  useEffect(() => {
    if (!id) {
      form.setFieldsValue({ items: [{}] })
      return
    }
    api<PR>('GET', `/purchase-requests/${id}`).then((pr) => {
      setLabels(Object.fromEntries(pr.items!.map((it) => [it.material_id, it.material_name])))
      form.setFieldsValue({
        title: pr.title, reason: pr.reason,
        items: pr.items!.map((it) => ({ material_id: it.material_id, quantity: it.quantity, est_price: Number(it.est_price) })),
      })
    })
  }, [id])

  // 输入关键字 → GET /materials?q=（后端走 ES，带同义词，搜"显示屏"也能找到"显示器"）
  // 三个坑：① 拼音输入法打"显示屏"时框里先出现 x、xi、xian……，每变一次都会触发搜索；
  // ② 先发的请求可能后回来（"x" 的结果盖掉"显示屏"的）；③ 下拉选项要换成新结果，不能一直往上追加。
  // 所以：停止输入 300ms 再搜（防抖）；每次请求编号，只用最后一次的结果；搜到的结果只放进这一行的选项（不影响别的行）。
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const seq = useRef(0)
  const search = (row: number) => (q: string) => {
    clearTimeout(timer.current)
    if (!q.trim()) return
    timer.current = setTimeout(async () => {
      const my = ++seq.current
      const r = await api<Page<Material>>('GET', `/materials?q=${encodeURIComponent(q.trim())}&size=50`)
      if (my !== seq.current) return // 已经有更新的搜索了，这次的结果作废
      setLabels((old) => ({ ...old, ...Object.fromEntries(r.list.map((m) => [m.id, `${m.code} ${m.name} ${m.spec}（${m.unit}）`])) }))
      setResults((old) => ({ ...old, [row]: r.list.map((m) => m.id) }))
    }, 300)
  }
  // 这一行的选项：这一行搜到的结果 + 这一行已经选中的那个（不然选中的名字显示不出来）；
  // 别的行已经选过的物料变灰：同一张申请里同一个物料只能一行（后端也会拒绝）
  const optionsFor = (row: number, name: number) => {
    const rows = (items ?? []) as { material_id?: number }[]
    const mine = rows[name]?.material_id
    const others = new Set(rows.filter((_, i) => i !== name).map((it) => it?.material_id))
    const ids = results[row] ?? []
    return [...(mine && !ids.includes(mine) ? [mine] : []), ...ids].map((mid) => ({
      value: mid, label: labels[mid] + (others.has(mid) ? '（已在其他行）' : ''), disabled: others.has(mid),
    }))
  }

  // 预估单价 = 启用供应商报价的均价（GET /materials/:id/quotes），只读：看不到是哪几家、各报多少。
  // 保存时后端按同样的规则再算一遍，前端传的价格不算数。
  // 没有报价的物料不能申请：单价留空，保存时这一行的校验不通过（后端也会拒绝）
  const [hints, setHints] = useState<Record<number, string>>({})
  const loadPrice = async (row: number, name: number, mid: number) => {
    const q = await api<MaterialQuotes>('GET', `/materials/${mid}/quotes`)
    form.setFieldValue(['items', name, 'est_price'], q.avg_price ? Number(q.avg_price) : undefined)
    setHints((h) => ({ ...h, [row]: q.avg_price ? `${q.quote_count} 家` : '' }))
    form.validateFields([['items', name, 'est_price']]).catch(() => {}) // 没报价时马上显示红字
  }

  const onFinish = async (v: any) => {
    setBusy(true)
    try {
      const body = { title: v.title, reason: v.reason ?? '', items: v.items.map((it: any) => ({ material_id: it.material_id, quantity: it.quantity })) }
      if (id) {
        await api('PUT', `/purchase-requests/${id}`, body)
        success('修改已保存，提交后重新审批')
        nav(`/purchase-requests/${id}`)
      } else {
        const pr = await api<PR>('POST', '/purchase-requests', body)
        success('草稿已保存，确认无误后点“提交审批”')
        nav(`/purchase-requests/${pr.id}`)
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card title={id ? '修改申请' : '新建采购申请'} style={{ maxWidth: 1080 }}>
      <Form form={form} layout="vertical" onFinish={onFinish}>
        <Form.Item name="title" label="标题" rules={[{ required: true }]}>
          <Input placeholder="如：研发部新员工显示器" />
        </Form.Item>
        <Form.Item name="reason" label="原因">
          <Input.TextArea rows={3} placeholder="为什么要买，审批人会看" />
        </Form.Item>
        <Form.List name="items">
          {(fields, { add, remove }) => (
            <>
              {/* 表头只写一次，下面每个物料一行 */}
              <div className="pr-line pr-line-head"><span>物料</span><span>数量</span><span>预估单价（各家报价的均价）</span><span>小计</span><span /></div>
              {fields.map((f) => (
                <div className="pr-line" key={f.key}>
                  <Form.Item name={[f.name, 'material_id']} rules={[{ required: true, message: '选物料' }]}>
                    {/* f.key 是这一行不变的编号（删掉前面的行，f.name 会变，f.key 不变），按它存这一行的搜索结果和提示 */}
                    <Select showSearch={{ filterOption: false, onSearch: search(f.key) }} options={optionsFor(f.key, f.name)}
                      placeholder="输入关键字搜物料" listHeight={400} popupMatchSelectWidth={560} aria-label="物料"
                      notFoundContent="输入关键字搜索（只有供应商报过价的物料）" onChange={(mid) => loadPrice(f.key, f.name, mid)} />
                  </Form.Item>
                  <Form.Item name={[f.name, 'quantity']} rules={[{ required: true, message: '填数量' }]}>
                    <InputNumber min={1} placeholder="数量" aria-label="数量" />
                  </Form.Item>
                  <Form.Item name={[f.name, 'est_price']} rules={[{ required: true, message: '还没有供应商报价，不能申请' }]}>
                    <InputNumber disabled precision={2} placeholder="选物料后带出" aria-label="预估单价" suffix={hints[f.key]} />
                  </Form.Item>
                  <span className="pr-line-sum">{money(String(lineAmount(items?.[f.name])))}</span>
                  {fields.length > 1 ? <Button type="text" shape="circle" icon={<DeleteOutlined />} title="删除这一行" aria-label="删除这一行" onClick={() => remove(f.name)} /> : <span />}
                </div>
              ))}
              <Form.Item>
                <Button onClick={() => add({})}>+ 加一行</Button>
              </Form.Item>
            </>
          )}
        </Form.List>
        <Typography.Paragraph strong>
          总金额：{money(String(total))}（{levelsHint(total)}）
        </Typography.Paragraph>
        <Button type="primary" htmlType="submit" loading={busy}>保存草稿</Button>
      </Form>
    </Card>
  )
}
