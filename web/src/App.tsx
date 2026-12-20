// 路由表和整体布局：左边菜单（按权限点显示）、中间页面、右边"采购助手"面板。
import {
  AccountBookFilled, AppstoreFilled, AuditOutlined, CarFilled, CheckSquareFilled, ContainerFilled, DashboardFilled, DownOutlined, FileTextFilled, InboxOutlined,
  LogoutOutlined, PlusOutlined, RadarChartOutlined, SafetyCertificateFilled, ShopFilled, ShoppingFilled, StarFilled, TagsFilled, TeamOutlined,
} from '@ant-design/icons'
import { Button, Dropdown, Menu } from 'antd'
import dayjs from 'dayjs'
import { Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useEffect, useState, type ReactNode } from 'react'
import { IconTile } from './components'
import type { Tint } from './theme'
import { BASE, success } from './api'
import { useAuth } from './auth'
import { LEVEL_NAME, ROLE_NAME } from './types'
import Login from './pages/Login'
import PRList from './pages/PRList'
import PRForm from './pages/PRForm'
import PRDetail from './pages/PRDetail'
import Todo, { Done } from './pages/Todo'
import POList from './pages/POList'
import PODetail from './pages/PODetail'
import InvoiceDetail from './pages/InvoiceDetail'
import Suppliers from './pages/Suppliers'
import Materials from './pages/Materials'
import Dashboard from './pages/admin/Dashboard'
import Users from './pages/admin/Users'
import AssistantPanel from './AssistantPanel'
import PriceScan from './pages/PriceScan'
import Payables from './pages/Payables'
import ReceiveTodo from './pages/ReceiveTodo'
import SupplierOrders from './pages/SupplierOrders'
import MyQuotes from './pages/MyQuotes'

// 菜单项：路径、名字、图标、需要的权限点（和后端路由上挂的权限点一致）
const MENU: { key: string; label: string; icon: ReactNode; tint: Tint; perm: string; not?: string[]; group: string }[] = [
  { key: '/admin/dashboard', label: '看板', icon: <DashboardFilled />, tint: 'blue', perm: 'dashboard:read', group: '管理后台' },
  { key: '/admin/users', label: '用户管理', icon: <TeamOutlined />, tint: 'indigo', perm: 'user:manage', group: '管理后台' },
  { key: '/admin/supplier-review', label: '供应商准入审核', icon: <SafetyCertificateFilled />, tint: 'green', perm: 'supplier:review', group: '管理后台' },
  { key: '/purchase-requests', label: '采购申请', icon: <FileTextFilled />, tint: 'orange', perm: 'pr:read', group: '业务' },
  { key: '/purchase-requests/new', label: '新建申请', icon: <PlusOutlined />, tint: 'blue', perm: 'pr:create', group: '业务' },
  { key: '/approvals/todo', label: '待我审批', icon: <AuditOutlined />, tint: 'pink', perm: 'pr:approve', group: '业务' },
  { key: '/approvals/done', label: '我已审批', icon: <CheckSquareFilled />, tint: 'green', perm: 'pr:approve', group: '业务' },
  { key: '/receipts/todo', label: '待我收货', icon: <InboxOutlined />, tint: 'teal', perm: 'receipt:confirm', group: '业务' },
  { key: '/purchase-orders/pending', label: '待下单', icon: <ShoppingFilled />, tint: 'pink', perm: 'po:write', group: '业务' },
  // 申请人在申请详情里按物料收货、供应商用"我的订单"，都不看这个全量订单列表
  { key: '/purchase-orders', label: '订单', icon: <ContainerFilled />, tint: 'purple', perm: 'po:read', not: ['receipt:confirm', 'supplier:order'], group: '业务' },
  { key: '/price-scan', label: '异常交易扫描', icon: <RadarChartOutlined />, tint: 'purple', perm: 'price:scan', group: '风控' },
  { key: '/payables', label: '应付发票', icon: <AccountBookFilled />, tint: 'green', perm: 'invoice:pay', group: '财务' },
  { key: '/my/orders', label: '我的订单', icon: <CarFilled />, tint: 'orange', perm: 'supplier:order', group: '供应商' },
  { key: '/my/quotes', label: '我的报价', icon: <TagsFilled />, tint: 'indigo', perm: 'quote:manage', group: '供应商' },
  { key: '/suppliers', label: '供应商', icon: <ShopFilled />, tint: 'teal', perm: 'supplier:read', group: '主数据' },
  { key: '/materials', label: '物料', icon: <AppstoreFilled />, tint: 'slate', perm: 'material:read', group: '主数据' },
]

// 窗口窄于某个宽度？（CSS 的 @media 管样式，菜单收成图标要告诉 antd，所以这里也要知道）
function useMedia(query: string) {
  const [hit, setHit] = useState(() => matchMedia(query).matches)
  useEffect(() => {
    const m = matchMedia(query)
    const f = () => setHit(m.matches)
    m.addEventListener('change', f)
    return () => m.removeEventListener('change', f)
  }, [query])
  return hit
}

const greeting = () => {
  const h = dayjs().hour()
  return h < 6 ? '夜深了' : h < 11 ? '早上好' : h < 13 ? '中午好' : h < 18 ? '下午好' : '晚上好'
}

const ASSISTANT_OPEN = 'assistant_open'

export default function App() {
  const { user, can, logout, loading } = useAuth()
  const nav = useNavigate()
  const loc = useLocation()
  const narrow = useMedia('(max-width: 1100px)')
  // 上次开着还是关着记在浏览器里；第一次来时，窗口够宽才默认打开（窄窗口里它会盖住页面）
  const [assistantOpen, setAssistantOpen] = useState(() => {
    const saved = localStorage.getItem(ASSISTANT_OPEN)
    return innerWidth > 1280 && saved !== '0'
  })
  const toggleAssistant = (open: boolean) => {
    setAssistantOpen(open)
    localStorage.setItem(ASSISTANT_OPEN, open ? '1' : '0')
  }

  if (loading) return <div className="splash"><img src={BASE + 'icon.svg'} alt="加载中" /></div>
  if (!user) {
    return (
      <Routes>
        <Route path="*" element={<Login />} />
      </Routes>
    )
  }

  const visible = MENU.filter((m) => can(m.perm) && !(m.not ?? []).some((p) => can(p)))
  const groups = [...new Set(visible.map((m) => m.group))].map((g) => ({
    type: 'group' as const,
    label: g,
    children: visible.filter((m) => m.group === g).map(({ key, label, icon, tint }) => ({ key, label, icon: <IconTile tint={tint}>{icon}</IconTile> })),
  }))
  // 当前路径对应哪个菜单：取最长的前缀匹配（/purchase-requests/12 → 采购申请）
  const selected = visible.map((m) => m.key).filter((k) => loc.pathname === k || loc.pathname.startsWith(k + '/')).sort((a, b) => b.length - a.length)[0]
  const home = can('dashboard:read') ? '/admin/dashboard' : can('supplier:order') ? '/my/orders' : can('invoice:pay') ? '/payables'
    : can('pr:approve') ? '/approvals/todo' : can('po:write') ? '/purchase-orders/pending' : '/purchase-requests'

  return (
    <div className={'app' + (assistantOpen ? ' with-assistant' : '')}>
      <aside className="sidebar glass">
        <div className="brand"><img src={BASE + 'icon.svg'} alt="" /><b>采购系统</b></div>
        <Menu mode="inline" inlineCollapsed={narrow} items={groups} selectedKeys={selected ? [selected] : []} onClick={(e) => nav(e.key)} />
      </aside>

      <main className="main">
        <header className="topbar glass">
          <div className="hello">
            <b>{greeting()}，{user.real_name}</b>
            <span>{dayjs().format('M 月 D 日 dddd')}</span>
          </div>
          <Button className="assistant-toggle" onClick={() => toggleAssistant(!assistantOpen)} icon={<StarFilled />} aria-expanded={assistantOpen}>
            {assistantOpen ? '收起助手' : '采购助手'}
          </Button>
          <Dropdown trigger={['click']} placement="bottomRight" menu={{
            items: [{ key: 'logout', label: '退出登录', icon: <LogoutOutlined />, danger: true }],
            onClick: () => { logout(); nav('/login'); success('已退出登录') },
          }}>
            <button className="me">
              <span className="avatar">{user.real_name.slice(0, 1)}</span>
              <span className="me-text">
                {user.real_name}
                <small>{ROLE_NAME[user.role]}{user.approval_level ? ' ' + LEVEL_NAME[user.approval_level] : ''}</small>
              </span>
              <DownOutlined />
            </button>
          </Dropdown>
        </header>

        {/* key 跟着路径变：换页面时这一层重新挂载，进场动画重新播一遍 */}
        <div className="page" key={loc.pathname}>
          <Routes>
            <Route path="/" element={<Navigate to={home} replace />} />
            <Route path="/login" element={<Navigate to={home} replace />} />
            <Route path="/purchase-requests" element={<PRList />} />
            <Route path="/purchase-requests/new" element={<PRForm />} />
            <Route path="/purchase-requests/:id" element={<PRDetail />} />
            <Route path="/purchase-requests/:id/edit" element={<PRForm />} />
            <Route path="/approvals/todo" element={<Todo />} />
            <Route path="/approvals/done" element={<Done />} />
            <Route path="/purchase-orders/pending" element={<POList key="pending" fixedStatus={0} title="待下单" />} />
            <Route path="/purchase-orders" element={<POList key="all" title="订单" />} />
            <Route path="/purchase-orders/:id" element={<PODetail />} />
            {can('price:scan') && <Route path="/price-scan" element={<PriceScan />} />}
            <Route path="/payables" element={<Payables />} />
            <Route path="/receipts/todo" element={<ReceiveTodo />} />
            <Route path="/my/orders" element={<SupplierOrders />} />
            <Route path="/my/quotes" element={<MyQuotes />} />
            <Route path="/invoices/:id" element={<InvoiceDetail />} />
            <Route path="/suppliers" element={<Suppliers key="all" />} />
            <Route path="/admin/supplier-review" element={<Suppliers key="review" reviewMode />} />
            <Route path="/materials" element={<Materials />} />
            <Route path="/admin/dashboard" element={<Dashboard />} />
            <Route path="/admin/users" element={<Users />} />
            <Route path="*" element={<Navigate to={home} replace />} />
          </Routes>
        </div>
      </main>

      {/* 关掉时只是藏起来，不卸载：正在生成的回答不会断 */}
      <AssistantPanel open={assistantOpen} onClose={() => toggleAssistant(false)} />
    </div>
  )
}
