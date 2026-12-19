// 右侧"采购助手"面板（6-2）：问题发到 POST /api/v1/assistant/chat，回答经 SSE 一段一段推回来。
// 不用浏览器自带的 EventSource：它只能发 GET、不能带 Authorization 头，所以用 fetch 读响应体的流。
import { Button, Dropdown, Input, Layout, Select, Typography } from 'antd'
import dayjs from 'dayjs'
import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, getToken } from './api'

type Step = { tool: string; args: string; result?: string }
// 第 6 章：助手起草的申请（后端 draft_purchase_request 的结果），用户点确认才真正建单、提交
type Draft = {
  title: string
  reason: string
  items: { material_id: number; name: string; quantity: number; est_price: string; amount: string }[]
  total: string
  state?: 'saving' | 'done' | 'cancelled' | 'superseded'
  prId?: number
  prNo?: string
}
type Turn = { role: 'user' | 'assistant'; content: string; steps?: Step[]; error?: string; draft?: Draft; model?: string }

// 后端推来的事件（internal/agent/agent.go 的 Event）
type Event = { type: 'delta' | 'tool_call' | 'tool_result' | 'draft' | 'done' | 'error'; text?: string; tool?: string; args?: string }

// 历史列表里的一行（后端 internal/memory/history.go 的 Conv）
type Conv = { id: string; title: string; updated_at: string }

// 当前对话 ID 记在浏览器里：刷新页面还接着这段聊，不会一刷新就"失忆"
const CONV_KEY = 'assistant_conv'
const MODEL_KEY = 'assistant_model' // 上次选的模型

export default function AssistantPanel() {
  const [turns, setTurns] = useState<Turn[]>([])
  const [input, setInput] = useState('')
  const [busy, setBusy] = useState(false)
  // 6-3：对话存在服务端 Redis，前端只记对话 ID；点"新对话"换一个 ID，旧的 7 天没动自动删
  const [convId, setConvId] = useState(() => localStorage.getItem(CONV_KEY) ?? crypto.randomUUID())
  const [convs, setConvs] = useState<Conv[] | null>(null) // 历史列表，null = 正在读
  const [models, setModels] = useState<string[]>([])
  const [model, setModel] = useState('')
  const bottom = useRef<HTMLDivElement>(null)

  useEffect(() => {
    localStorage.setItem(CONV_KEY, convId)
  }, [convId])

  // 能选哪些模型由后端问 AI 网关；上次选的还在就接着用，不在了（被停用）就回到默认的
  useEffect(() => {
    api<{ default: string; models: string[] }>('GET', '/assistant/models').then(
      (r) => {
        const saved = localStorage.getItem(MODEL_KEY) ?? ''
        setModels(r.models)
        setModel(r.models.includes(saved) ? saved : r.default)
      },
      () => {}, // api() 已经弹了错误提示；不选模型也能发，后端用默认的
    )
  }, [])

  // 打开一段对话：换成它的 ID，从后端读回记录画出来。之后再发的话，后端接着这段对话的记忆往下聊
  const openConv = async (id: string) => {
    setConvId(id)
    setTurns([])
    setBusy(true)
    try {
      setTurns(await api<Turn[]>('GET', `/assistant/conversations/${id}`))
    } catch {
      // api() 已经弹了错误提示
    } finally {
      setBusy(false)
    }
    setTimeout(() => bottom.current?.scrollIntoView({ block: 'end' }))
  }

  // 刷新页面：打开上次那段对话
  useEffect(() => {
    openConv(convId)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  // 点"历史"时才去读列表，保证是最新的
  const loadConvs = () => {
    setConvs(null)
    api<Conv[]>('GET', '/assistant/conversations').then(setConvs, () => setConvs([]))
  }

  // 改最后一条（正在生成的助手回答）
  const patchLast = (f: (t: Turn) => Turn) =>
    setTurns((ts) => [...ts.slice(0, -1), f(ts[ts.length - 1])])

  const onEvent = (e: Event) => {
    if (e.type === 'delta') patchLast((t) => ({ ...t, content: t.content + e.text }))
    if (e.type === 'tool_call') patchLast((t) => ({ ...t, steps: [...(t.steps ?? []), { tool: e.tool!, args: e.args ?? '' }] }))
    if (e.type === 'tool_result')
      patchLast((t) => ({ ...t, steps: t.steps?.map((s, i) => (i === t.steps!.length - 1 ? { ...s, result: e.text } : s)) }))
    if (e.type === 'draft')
      // 新草稿到了：之前还没确认的卡片作废，免得用户点到旧的（比如"改成 10 台"之后又点了 20 台那张）
      setTurns((ts) =>
        ts.map((t, j) =>
          j === ts.length - 1
            ? { ...t, draft: JSON.parse(e.text!) }
            : t.draft && !t.draft.state
              ? { ...t, draft: { ...t.draft, state: 'superseded' } }
              : t,
        ),
      )
    if (e.type === 'error') patchLast((t) => ({ ...t, error: e.text }))
    bottom.current?.scrollIntoView({ block: 'end' })
  }

  // 改第 i 条的草稿
  const patchDraft = (i: number, d: Partial<Draft>) =>
    setTurns((ts) => ts.map((t, j) => (j === i && t.draft ? { ...t, draft: { ...t.draft, ...d } } : t)))

  // 用户点"确认提交"：走和"新建申请"页面一样的两个接口（建草稿 → 提交审批），权限、算价、审批流全部照旧。
  // 提交的是卡片上显示的内容，不是模型的原话：用户看见什么就提交什么。
  const confirm = async (i: number, d: Draft) => {
    patchDraft(i, { state: 'saving' })
    try {
      const pr = await api<{ id: number; pr_no: string }>('POST', '/purchase-requests', {
        title: d.title,
        reason: d.reason,
        items: d.items.map((it) => ({ material_id: it.material_id, quantity: it.quantity })),
      })
      await api('POST', `/purchase-requests/${pr.id}/submit`)
      patchDraft(i, { state: 'done', prId: pr.id, prNo: pr.pr_no })
    } catch {
      patchDraft(i, { state: undefined }) // api() 已经弹了错误提示，卡片恢复成可以再点
    }
  }

  const send = async () => {
    const q = input.trim()
    if (!q || busy) return
    setTurns((ts) => [...ts, { role: 'user', content: q }, { role: 'assistant', content: '', steps: [], model }])
    setInput('')
    setBusy(true)
    try {
      const resp = await fetch('/api/v1/assistant/chat', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + getToken() },
        body: JSON.stringify({ conversation_id: convId, message: q, model }), // 历史由后端从 Redis 读（6-3）
      })
      if (!resp.ok || !resp.body) {
        const j = await resp.json().catch(() => ({ msg: String(resp.status) }))
        onEvent({ type: 'error', text: j.msg })
        return
      }
      const reader = resp.body.getReader()
      const decoder = new TextDecoder()
      let buf = ''
      for (;;) {
        const { done, value } = await reader.read() // 收到一块就返回，不等整个响应结束
        if (done) break
        buf += decoder.decode(value, { stream: true })
        const parts = buf.split('\n\n') // SSE 用空行分隔事件
        buf = parts.pop()! // 最后一段可能还没收完整，留到下一次
        for (const p of parts) if (p.startsWith('data: ')) onEvent(JSON.parse(p.slice(6)))
      }
    } catch (err) {
      onEvent({ type: 'error', text: '网络错误：' + String(err) })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Layout.Sider width={340} theme="light" style={{ borderLeft: '1px solid #eee', padding: 16 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <Typography.Title level={5} style={{ margin: 0 }}>采购助手</Typography.Title>
        <div style={{ display: 'flex', gap: 8 }}>
          <Dropdown
            trigger={['click']}
            placement="bottomRight" // 面板在最右边，菜单往左展开，不然会伸出窗口
            disabled={busy}
            onOpenChange={(open) => open && loadConvs()}
            menu={{
              selectedKeys: [convId],
              onClick: ({ key }) => {
                if (key !== convId) openConv(key)
              },
              style: { maxHeight: 400, overflowY: 'auto' },
              items:
                convs === null
                  ? [{ key: 'loading', label: '读取中…', disabled: true }]
                  : convs.length === 0
                    ? [{ key: 'none', label: '还没有历史对话', disabled: true }]
                    : convs.map((c) => ({
                        key: c.id,
                        label: (
                          <div style={{ width: 240 }}>
                            <div style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{c.title || '（没有标题）'}</div>
                            <div style={{ color: '#888', fontSize: 12 }}>{dayjs(c.updated_at).format('MM-DD HH:mm')}</div>
                          </div>
                        ),
                      })),
            }}
          >
            <Button size="small">历史</Button>
          </Dropdown>
          <Button
            size="small"
            disabled={busy}
            onClick={() => {
              setConvId(crypto.randomUUID())
              setTurns([])
            }}
          >
            新对话
          </Button>
        </div>
      </div>
      <div style={{ height: 'calc(100vh - 270px)', overflowY: 'auto', fontSize: 13 }}>
        {turns.length === 0 && (
          <p style={{ color: '#888' }}>可以问："显示器现在各家报价平均多少？" "帮我采购 20 台 27 寸显示器，预算 3 万"</p>
        )}
        {turns.map((t, i) =>
          t.role === 'user' ? (
            <div key={i} style={{ margin: '8px 0', padding: '6px 10px', background: '#e6f4ff', borderRadius: 6 }}>{t.content}</div>
          ) : (
            <div key={i} style={{ margin: '8px 0' }}>
              {t.steps?.map((s, j) => (
                <div key={j} style={{ color: '#888', fontSize: 12 }}>
                  🔧 {s.tool}({s.args}) {s.result === undefined ? '…' : s.result.startsWith('{"error"') ? '✗ ' + s.result : '✓'}
                </div>
              ))}
              <div style={{ whiteSpace: 'pre-wrap' }}>{t.content || (busy && i === turns.length - 1 ? '思考中…' : '')}</div>
              {t.draft && <DraftCard d={t.draft} onConfirm={() => confirm(i, t.draft!)} onCancel={() => patchDraft(i, { state: 'cancelled' })} />}
              {t.model && t.content && <div style={{ color: '#aaa', fontSize: 12 }}>{t.model}</div>}
              {t.error && <div style={{ color: '#cf1322' }}>{t.error}</div>}
            </div>
          ),
        )}
        <div ref={bottom} />
      </div>
      <Select
        size="small"
        style={{ width: '100%', marginBottom: 8 }}
        value={model || undefined}
        placeholder="默认模型"
        disabled={busy}
        options={models.map((m) => ({ value: m, label: m }))}
        onChange={(m) => {
          setModel(m)
          localStorage.setItem(MODEL_KEY, m)
        }}
      />
      <Input.TextArea
        value={input}
        onChange={(e) => setInput(e.target.value)}
        onPressEnter={(e) => {
          if (!e.shiftKey) {
            e.preventDefault()
            send()
          }
        }}
        placeholder="问点什么…（Enter 发送，Shift+Enter 换行）"
        autoSize={{ minRows: 2, maxRows: 4 }}
        disabled={busy}
      />
      <Button type="primary" block style={{ marginTop: 8 }} onClick={send} loading={busy}>
        发送
      </Button>
    </Layout.Sider>
  )
}

// 确认卡片：把草稿原样摆出来，用户核对后自己点。没点之前数据库里什么都没有。
function DraftCard({ d, onConfirm, onCancel }: { d: Draft; onConfirm: () => void; onCancel: () => void }) {
  return (
    <div style={{ marginTop: 8, padding: 10, border: '1px solid #faad14', borderRadius: 6, background: '#fffbe6' }}>
      <b>待确认的采购申请</b>
      <div>标题：{d.title}</div>
      {d.reason && <div>理由：{d.reason}</div>}
      {d.items.map((it) => (
        <div key={it.material_id}>
          · {it.name} × {it.quantity}，预估单价 {it.est_price}，小计 {it.amount}
        </div>
      ))}
      <div style={{ fontWeight: 'bold' }}>预估总额：{d.total}</div>
      {d.state === 'done' ? (
        <div style={{ color: '#389e0d' }}>
          已提交审批：<Link to={`/purchase-requests/${d.prId}`}>{d.prNo}</Link>
        </div>
      ) : d.state === 'cancelled' ? (
        <div style={{ color: '#888' }}>已取消，没有保存</div>
      ) : d.state === 'superseded' ? (
        <div style={{ color: '#888' }}>已被下面的新草稿替代，没有保存</div>
      ) : (
        <div style={{ marginTop: 6, display: 'flex', gap: 8 }}>
          <Button type="primary" size="small" loading={d.state === 'saving'} onClick={onConfirm}>
            确认提交
          </Button>
          <Button size="small" disabled={d.state === 'saving'} onClick={onCancel}>
            取消
          </Button>
        </div>
      )}
    </div>
  )
}
