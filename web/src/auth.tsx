// 登录状态：当前用户和他的权限点。权限点来自 GET /me（后端 auth/perm.go 那张表），
// 页面按权限点决定显示哪些菜单、按钮；真正的检查还在后端（前端藏按钮只是体验，不是安全）。
import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { api, getToken, setToken } from './api'
import type { User } from './types'

type Auth = {
  user: User | null
  perms: string[]
  can: (perm: string) => boolean
  login: (username: string, password: string) => Promise<void>
  logout: () => void
  loading: boolean
}

const Ctx = createContext<Auth>(null!)
export const useAuth = () => useContext(Ctx)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null)
  const [perms, setPerms] = useState<string[]>([])
  const [loading, setLoading] = useState(!!getToken())

  const loadMe = async () => {
    const me = await api<{ user: User; perms: string[] }>('GET', '/me')
    setUser(me.user)
    setPerms(me.perms)
  }

  useEffect(() => {
    if (getToken()) loadMe().finally(() => setLoading(false)) // 刷新页面：用存着的 token 取回当前用户
  }, [])

  const login = async (username: string, password: string) => {
    const r = await api<{ token: string }>('POST', '/auth/login', { username, password })
    setToken(r.token)
    await loadMe()
  }
  const logout = () => {
    setToken(null)
    setUser(null)
    setPerms([])
  }
  return <Ctx.Provider value={{ user, perms, can: (p) => perms.includes(p), login, logout, loading }}>{children}</Ctx.Provider>
}
