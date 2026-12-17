import { Alert, Button, Card, Form, Input } from 'antd'
import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useAuth } from '../auth'

export default function Login() {
  const { login } = useAuth()
  const nav = useNavigate()
  const [busy, setBusy] = useState(false)
  const onFinish = async (v: { username: string; password: string }) => {
    setBusy(true)
    try {
      await login(v.username, v.password)
      nav('/')
    } catch {
      /* 错误提示已经由 api() 弹出 */
    } finally {
      setBusy(false)
    }
  }
  return (
    <div style={{ display: 'flex', justifyContent: 'center', paddingTop: 120, background: '#f5f7fa', minHeight: '100vh' }}>
      <Card title="采购系统 登录" style={{ width: 380, height: 'fit-content' }}>
        <Form onFinish={onFinish} layout="vertical">
          <Form.Item name="username" label="用户名" rules={[{ required: true }]}>
            <Input autoFocus />
          </Form.Item>
          <Form.Item name="password" label="密码" rules={[{ required: true }]}>
            <Input.Password />
          </Form.Item>
          <Button type="primary" htmlType="submit" block loading={busy}>登录</Button>
        </Form>
        <Alert style={{ marginTop: 16 }} type="info" showIcon
          title="本地演示账号：zhangsan 申请人、lisi 审批人、chenqi 采购员、huaxin 供应商、caiwu 财务、admin 管理员" />
      </Card>
    </div>
  )
}
