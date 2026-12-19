// 右侧"采购助手"面板（6-2）：问题发到 POST /api/v1/assistant/chat，回答经 SSE 一段一段推回来。
// 不用浏览器自带的 EventSource：它只能发 GET、不能带 Authorization 头，所以用 fetch 读响应体的流。
import {
  ArrowUpOutlined, CheckCircleFilled, CloseCircleFilled, CloseOutlined, CompressOutlined, EditOutlined, ExpandAltOutlined, FileTextFilled, HistoryOutlined,
  LoadingOutlined, StarFilled,
} from '@ant-design/icons'
import { Button, Dropdown, Input, Select, Tooltip } from 'antd'
import dayjs from 'dayjs'
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { Link } from 'react-router-dom'
import { api, getToken } from './api'
import { useAuth } from './auth'
import { IconTile } from './components'
import RichText from './RichText'
import { money } from './types'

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

// 工具名（后端 internal/agent/tools.go）→ 给人看的说法
const TOOL_NAME: Record<string, string> = {
  search_materials: '搜索物料', get_price_history: '查历史成交价', list_purchase_requests: '查采购申请', draft_purchase_request: '起草采购申请', search_policy: '查采购制度',
}

// ---- 面板大小 ----
// 宽高存在 CSS 变量 --aw、--ah 里（styles.css 用它们算面板和中间页面的宽度）。拖动时只改变量、不走 React 状态：
// 一秒要变几十次，每次都把所有消息重新渲染一遍会卡。松手后记到 localStorage，下次打开还是这么大。
const SIZE_KEY = 'assistant_size'
const W = { min: 320, normal: 380, wide: 680, max: 960 }
const MIN_H = 420
const GAP = 12 // 面板离窗口边的距离，和 styles.css 的 --gap 一致
const root = document.documentElement.style
type Size = { w: number; h: number | null } // h 为 null = 占满窗口高度

function applySize({ w, h }: Size) {
  root.setProperty('--aw', w + 'px')
  root.setProperty('--ah', h === null ? '100dvh' : h + 'px')
}
function loadSize(): Size {
  try {
    const v = JSON.parse(localStorage.getItem(SIZE_KEY)!)
    if (typeof v?.w === 'number') return { w: v.w, h: typeof v.h === 'number' ? v.h : null }
  } catch {
    // 存的内容坏了就用默认大小
  }
  return { w: W.normal, h: null }
}

function useResize() {
  const [size] = useState(() => ({ now: loadSize() }))
  const [wide, setWide] = useState(size.now.w > 520)
  const [dragging, setDragging] = useState(false)
  useLayoutEffect(() => applySize(size.now), [size])

  const set = (w: number, h: number | null) => {
    const full = innerHeight - 2 * GAP
    size.now = {
      w: Math.round(Math.max(Math.min(w, W.max, innerWidth - 2 * GAP), W.min)),
      h: h === null || h > full - 12 ? null : Math.round(Math.max(h, MIN_H)), // 拉到离顶部很近就贴满
    }
    applySize(size.now)
  }
  const save = () => {
    localStorage.setItem(SIZE_KEY, JSON.stringify(size.now))
    setWide(size.now.w > 520)
  }
  // 面板贴着窗口右下角，所以往左拉变宽、往上拉变高
  const handle = (x: boolean, y: boolean) => ({
    onPointerDown: (e: PointerEvent<HTMLDivElement>) => {
      e.preventDefault()
      e.currentTarget.setPointerCapture(e.pointerId) // 鼠标移出这条细边也继续跟手
      setDragging(true)
    },
    onPointerMove: (e: PointerEvent<HTMLDivElement>) => {
      if (e.currentTarget.hasPointerCapture(e.pointerId))
        set(x ? innerWidth - GAP - e.clientX : size.now.w, y ? innerHeight - GAP - e.clientY : size.now.h)
    },
    onLostPointerCapture: () => {
      setDragging(false)
      save()
    },
    onDoubleClick: () => {
      set(x ? W.normal : size.now.w, y ? null : size.now.h)
      save()
    },
    // 键盘也能调：Tab 选中边框后按方向键
    onKeyDown: (e: KeyboardEvent) => {
      const dw = x ? { ArrowLeft: 24, ArrowRight: -24 }[e.key] : undefined
      const dh = y ? { ArrowUp: 24, ArrowDown: -24 }[e.key] : undefined
      if (!dw && !dh) return
      e.preventDefault()
      set(size.now.w + (dw ?? 0), dh ? (size.now.h ?? innerHeight - 2 * GAP) + dh : size.now.h)
      save()
    },
  })
  const toggleWide = () => {
    set(wide ? W.normal : W.wide, null)
    save()
  }
  return { wide, dragging, handle, toggleWide }
}

export default function AssistantPanel({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { can } = useAuth()
  const { wide, dragging, handle, toggleWide } = useResize()
  const [turns, setTurns] = useState<Turn[]>([])
  const [input, setInput] = useState('')
  const [busy, setBusy] = useState(false)
  // 6-3：对话存在服务端 Redis，前端只记对话 ID；点"新对话"换一个 ID，旧的 7 天没动自动删
  const [convId, setConvId] = useState(() => localStorage.getItem(CONV_KEY) ?? crypto.randomUUID())
  const [convs, setConvs] = useState<Conv[] | null>(null) // 历史列表，null = 正在读
  const [models, setModels] = useState<string[]>([])
  const [model, setModel] = useState('')
  const list = useRef<HTMLDivElement>(null)
  const stick = useRef(true) // 停在底部时才跟着新内容往下滚；用户往上翻看旧消息时不拽他下来
  useLayoutEffect(() => {
    if (stick.current && list.current) list.current.scrollTop = list.current.scrollHeight
  }, [turns])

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
    stick.current = true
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

  const send = async (text = input) => {
    const q = text.trim()
    if (!q || busy) return
    stick.current = true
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

  const ideas = [
    '显示器现在各家报价平均多少？',
    ...(can('pr:create') ? ['帮我采购 20 台 27 寸显示器，预算 3 万'] : []),
    '采购金额多大要总经理审批？',
  ]

  return (
    <section className={`assistant glass${open ? '' : ' closed'}${dragging ? ' dragging' : ''}`} aria-label="采购助手" inert={!open}>
      <div className="grip grip-x" role="separator" aria-orientation="vertical" aria-label="拖动调整宽度" title="拖动调整宽度，双击还原" tabIndex={0} {...handle(true, false)} />
      <div className="grip grip-y" role="separator" aria-orientation="horizontal" aria-label="拖动调整高度" title="拖动调整高度，双击还原" tabIndex={0} {...handle(false, true)} />
      <div className="grip grip-xy" title="拖动调整大小，双击还原" {...handle(true, true)} />

      <header>
        <span className={'orb' + (busy ? ' busy' : '')}><StarFilled /></span>
        <div className="who"><b>采购助手</b><span>{busy ? '正在回答' : '查价格、起草申请、问制度'}</span></div>
        <Dropdown
          trigger={['click']}
          placement="bottomRight" // 面板在最右边，菜单往左展开，不然会伸出窗口
          disabled={busy}
          onOpenChange={(o) => o && loadConvs()}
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
                        <div className="conv">
                          <div>{c.title || '（没有标题）'}</div>
                          <span>{dayjs(c.updated_at).format('MM-DD HH:mm')}</span>
                        </div>
                      ),
                    })),
          }}
        >
          <Button type="text" shape="circle" icon={<HistoryOutlined />} title="历史对话" aria-label="历史对话" />
        </Dropdown>
        <Button
          type="text" shape="circle" icon={<EditOutlined />} title="新对话" aria-label="新对话"
          disabled={busy}
          onClick={() => {
            setConvId(crypto.randomUUID())
            setTurns([])
          }}
        />
        <Button type="text" shape="circle" icon={wide ? <CompressOutlined /> : <ExpandAltOutlined />} title={wide ? '还原' : '放大'} aria-label={wide ? '还原' : '放大'} onClick={toggleWide} />
        <Button type="text" shape="circle" icon={<CloseOutlined />} title="收起" aria-label="收起" onClick={onClose} />
      </header>

      <div
        className="chat"
        ref={list}
        onScroll={(e) => {
          const el = e.currentTarget
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40
        }}
      >
        {turns.length === 0 && !busy && (
          <div className="welcome">
            <span className="orb big"><StarFilled /></span>
            <h3>想买点什么，或者想查什么？</h3>
            {ideas.map((q) => <button key={q} onClick={() => send(q)}>{q}</button>)}
          </div>
        )}
        {turns.map((t, i) =>
          t.role === 'user' ? (
            <div key={i} className="msg user">{t.content}</div>
          ) : (
            <div key={i} className="msg bot">
              {t.steps?.map((st, j) => <StepPill key={j} s={st} />)}
              {t.content ? (
                <div className="bubble"><RichText text={t.content} /></div>
              ) : (
                busy && i === turns.length - 1 && !t.error && <div className="bubble typing" role="status" aria-label="思考中"><i /><i /><i /></div>
              )}
              {t.draft && <DraftCard d={t.draft} onConfirm={() => confirm(i, t.draft!)} onCancel={() => patchDraft(i, { state: 'cancelled' })} />}
              {t.error && <div className="bubble err">{t.error}</div>}
              {t.model && t.content && <div className="by">{t.model}</div>}
            </div>
          ),
        )}
      </div>

      <div className="composer">
        <Input.TextArea
          variant="borderless"
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onPressEnter={(e) => {
            // isComposing：拼音输入法里按回车是选字，不是发送
            if (!e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault()
              send()
            }
          }}
          placeholder="问点什么…"
          title="Enter 发送，Shift+Enter 换行"
          aria-label="问采购助手"
          autoSize={{ minRows: 1, maxRows: 6 }}
        />
        <div className="composer-bar">
          <Select
            size="small"
            variant="borderless"
            popupMatchSelectWidth={false}
            value={model || undefined}
            placeholder="默认模型"
            aria-label="模型"
            disabled={busy}
            options={models.map((m) => ({ value: m, label: m }))}
            onChange={(m) => {
              setModel(m)
              localStorage.setItem(MODEL_KEY, m)
            }}
          />
          <Button type="primary" shape="circle" icon={<ArrowUpOutlined />} aria-label="发送" onClick={() => send()} loading={busy} disabled={!input.trim() && !busy} />
        </div>
      </div>
    </section>
  )
}

// 助手查了什么：一个小胶囊，鼠标放上去看传给工具的参数（出错时看错误原因）
function StepPill({ s }: { s: Step }) {
  const failed = s.result?.startsWith('{"error"')
  return (
    <Tooltip title={<span style={{ wordBreak: 'break-all' }}>{`${s.tool}(${s.args})`}{failed && <><br />{s.result}</>}</span>} placement="topLeft">
      <span className={'step' + (failed ? ' failed' : '')} tabIndex={0}>
        {s.result === undefined ? <LoadingOutlined /> : failed ? <CloseCircleFilled /> : <CheckCircleFilled />}
        {TOOL_NAME[s.tool] ?? s.tool}{failed && '，没成功'}
      </span>
    </Tooltip>
  )
}

// 确认卡片：把草稿原样摆出来，用户核对后自己点。没点之前数据库里什么都没有。
function DraftCard({ d, onConfirm, onCancel }: { d: Draft; onConfirm: () => void; onCancel: () => void }) {
  const waiting = !d.state || d.state === 'saving'
  return (
    <div className={'draft' + (d.state === 'cancelled' || d.state === 'superseded' ? ' off' : '')}>
      <div className="draft-head">
        <IconTile tint="orange" size={34}><FileTextFilled /></IconTile>
        <div><small>{waiting ? '待确认的采购申请' : '采购申请'}</small><b>{d.title}</b></div>
      </div>
      {d.reason && <p>{d.reason}</p>}
      <ul>
        {d.items.map((it) => (
          <li key={it.material_id}>
            <div>{it.name}<small>{it.quantity} × {money(it.est_price)}（预估单价）</small></div>
            <b>{money(it.amount)}</b>
          </li>
        ))}
        <li className="sum"><div>预估总额</div><b>{money(d.total)}</b></li>
      </ul>
      {d.state === 'done' ? (
        <div className="draft-done"><CheckCircleFilled /> 已提交审批：<Link to={`/purchase-requests/${d.prId}`}>{d.prNo}</Link></div>
      ) : d.state === 'cancelled' ? (
        <div className="draft-note">已取消，没有保存</div>
      ) : d.state === 'superseded' ? (
        <div className="draft-note">已被下面的新草稿替代，没有保存</div>
      ) : (
        <div className="draft-btns">
          <Button disabled={d.state === 'saving'} onClick={onCancel}>取消</Button>
          <Button type="primary" loading={d.state === 'saving'} onClick={onConfirm}>确认提交</Button>
        </div>
      )}
    </div>
  )
}
