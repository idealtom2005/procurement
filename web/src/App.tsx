// 路由表和整体布局：左边菜单（按权限点显示）、中间页面、右边"采购助手"面板。
import { Button, Layout, Menu, Space, Spin, Typography } from 'antd'
import { Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useState } from 'react'
import { useAuth } from './auth'
import { LEVEL_NAME, ROLE_NAME } from './types'
import Login from './pages/Login'
import PRList from './pages/PRList'
import PRForm from './pages/PRForm'
import PRDetail from './pages/PRDetail'
import Todo from './pages/Todo'
import POList from './pages/POList'
import PODetail from './pages/PODetail'
import InvoiceDetail from './pages/InvoiceDetail'
import Suppliers from './pages/Suppliers'
import Materials from './pages/Materials'
import Dashboard from './pages/admin/Dashboard'
import Users from './pages/admin/Users'
import AssistantPanel from './AssistantPanel'
import Payables from './pages/Payables'
import ReceiveTodo from './pages/ReceiveTodo'
import SupplierOrders from './pages/SupplierOrders'
import MyQuotes from './pages/MyQuotes'

// 菜单项：路径、名字、需要的权限点（和后端路由上挂的权限点一致）
const MENU: { key: string; label: string; perm: string; not?: string[]; group: string }[] = [
  { key: '/admin/dashboard', label: '看板', perm: 'dashboard:read', group: '管理后台' },
  { key: '/admin/users', label: '用户管理', perm: 'user:manage', group: '管理后台' },
  { key: '/admin/supplier-review', label: '供应商准入审核', perm: 'supplier:review', group: '管理后台' },
  { key: '/purchase-requests', label: '采购申请', perm: 'pr:read', group: '业务' },
  { key: '/purchase-requests/new', label: '新建申请', perm: 'pr:create', group: '业务' },
  { key: '/approvals/todo', label: '待我审批', perm: 'pr:approve', group: '业务' },
  { key: '/receipts/todo', label: '待我收货', perm: 'receipt:confirm', group: '业务' },
  { key: '/purchase-orders/pending', label: '待下单', perm: 'po:write', group: '业务' },
  // 申请人在申请详情里按物料收货、供应商用"我的订单"，都不看这个全量订单列表
  { key: '/purchase-orders', label: '订单', perm: 'po:read', not: ['receipt:confirm', 'supplier:order'], group: '业务' },
  { key: '/payables', label: '应付发票', perm: 'invoice:pay', group: '财务' },
  { key: '/my/orders', label: '我的订单', perm: 'supplier:order', group: '供应商' },
  { key: '/my/quotes', label: '我的报价', perm: 'quote:manage', group: '供应商' },
  { key: '/suppliers', label: '供应商', perm: 'supplier:read', group: '主数据' },
  { key: '/materials', label: '物料', perm: 'material:read', group: '主数据' },
]

export default function App() {
  const { user, can, logout, loading } = useAuth()
  const nav = useNavigate()
  const loc = useLocation()
  const [assistantOpen, setAssistantOpen] = useState(true)

  if (loading) return <Spin style={{ marginTop: 200, width: '100%' }} />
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
    children: visible.filter((m) => m.group === g).map(({ key, label }) => ({ key, label })),
  }))
  // 当前路径对应哪个菜单：取最长的前缀匹配（/purchase-requests/12 → 采购申请）
  const selected = visible.map((m) => m.key).filter((k) => loc.pathname === k || loc.pathname.startsWith(k + '/')).sort((a, b) => b.length - a.length)[0]
  const home = can('dashboard:read') ? '/admin/dashboard' : can('supplier:order') ? '/my/orders' : can('invoice:pay') ? '/payables'
    : can('pr:approve') ? '/approvals/todo' : can('po:write') ? '/purchase-orders/pending' : '/purchase-requests'

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Layout.Header style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', background: '#fff', borderBottom: '1px solid #eee', padding: '0 20px' }}>
        <Typography.Title level={4} style={{ margin: 0 }}>采购系统</Typography.Title>
        <Space>
          <span>
            {user.real_name}（{ROLE_NAME[user.role]}
            {user.approval_level ? ' · ' + LEVEL_NAME[user.approval_level] : ''}）
          </span>
          <Button size="small" onClick={() => setAssistantOpen(!assistantOpen)}>{assistantOpen ? '收起助手' : '采购助手'}</Button>
          <Button size="small" onClick={() => { logout(); nav('/login') }}>退出</Button>
        </Space>
      </Layout.Header>
      <Layout>
        <Layout.Sider width={190} theme="light" style={{ borderRight: '1px solid #eee' }}>
          <Menu mode="inline" items={groups} selectedKeys={selected ? [selected] : []} onClick={(e) => nav(e.key)} style={{ borderInlineEnd: 'none' }} />
        </Layout.Sider>
        <Layout.Content style={{ padding: 20, overflow: 'auto' }}>
          <Routes>
            <Route path="/" element={<Navigate to={home} replace />} />
            <Route path="/login" element={<Navigate to={home} replace />} />
            <Route path="/purchase-requests" element={<PRList />} />
            <Route path="/purchase-requests/new" element={<PRForm />} />
            <Route path="/purchase-requests/:id" element={<PRDetail />} />
            <Route path="/purchase-requests/:id/edit" element={<PRForm />} />
            <Route path="/approvals/todo" element={<Todo />} />
            <Route path="/purchase-orders/pending" element={<POList key="pending" fixedStatus={0} title="待下单" />} />
            <Route path="/purchase-orders" element={<POList key="all" title="订单" />} />
            <Route path="/purchase-orders/:id" element={<PODetail />} />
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
        </Layout.Content>
        {assistantOpen && <AssistantPanel />}
      </Layout>
    </Layout>
  )
}
