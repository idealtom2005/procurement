// 页面调后端只走这一个函数：带上 token，按后端的 {code, msg, data} 解包，出错弹提示。
// 地址只写 /app/api/v1/...，不写域名和端口：开发时 Vite 转发、上线时 nginx 转发到 Go 服务。
import { message } from 'antd'

// 系统放在哪个路径下，以 / 结尾（vite.config.ts 的 base，现在是 /app/）
export const BASE = import.meta.env.BASE_URL
const TOKEN_KEY = 'token'
export const getToken = () => localStorage.getItem(TOKEN_KEY)
export const setToken = (t: string | null) => (t ? localStorage.setItem(TOKEN_KEY, t) : localStorage.removeItem(TOKEN_KEY))

export class ApiError extends Error {
  constructor(public status: number, public code: number, msg: string) {
    super(msg)
  }
}

export async function api<T = any>(method: string, path: string, body?: unknown, headers?: Record<string, string>): Promise<T> {
  const token = getToken()
  const res = await fetch(BASE + 'api/v1' + path, {
    method,
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: 'Bearer ' + token } : {}),
      ...headers,
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const json = await res.json().catch(() => ({ code: -1, msg: '服务器没有返回 JSON（' + res.status + '）' }))
  if (res.status === 401 && path !== '/auth/login') {
    setToken(null) // token 过期或无效：回登录页
    location.href = BASE + 'login'
  }
  if (json.code !== 0) {
    message.error(json.msg + (json.request_id ? `（请求编号 ${json.request_id}）` : ''))
    throw new ApiError(res.status, json.code, json.msg)
  }
  return json.data as T
}

// 操作成功的提示。失败的 api() 已经弹了，所以每个会改数据的按钮在请求成功后调一次这个就行
export const success = (text: string) => message.success(text)

// 读 SSE 流（采购助手、异常扫描）：收到一块处理一块，不等整个响应结束。每个事件是一行 "data: {json}"，事件之间空一行
export async function readSSE<E>(resp: Response, onEvent: (e: E) => void) {
  const reader = resp.body!.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) return
    buf += decoder.decode(value, { stream: true })
    const parts = buf.split('\n\n')
    buf = parts.pop()! // 最后一段可能还没收完整，留到下一次
    for (const p of parts) if (p.startsWith('data: ')) onEvent(JSON.parse(p.slice(6)))
  }
}

// 下单、收货这种"做两遍会出事"的接口带幂等键（后端 4-7 的幂等中间件）：同一次点击重试用同一个键
export const idemKey = () => (crypto.randomUUID ? crypto.randomUUID() : Date.now() + '-' + Math.random().toString(36).slice(2)) // 非 https、非 localhost 时没有 randomUUID

export type Page<T> = { list: T[]; total: number; page: number; size: number }
