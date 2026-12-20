import { AccountBookFilled, AppstoreFilled, AuditOutlined, CarFilled, FileTextFilled, LockFilled, ShoppingFilled, UserOutlined } from '@ant-design/icons'
import { Button, Form, Input, type InputRef } from 'antd'
import { useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { BASE } from '../api'
import { useAuth } from '../auth'
import { IconTile } from '../components'

// 本地演示账号：点一下填好用户名，密码自己输
const DEMO = [
  ['zhangsan', '申请人'], ['lisi', '审批人'], ['chenqi', '采购员'], ['huaxin', '供应商'], ['caiwu', '财务'], ['admin', '管理员'],
]

export default function Login() {
  const { login } = useAuth()
  const nav = useNavigate()
  const [form] = Form.useForm()
  const username = Form.useWatch('username', form)
  const password = useRef<InputRef>(null)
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
    <div className="login">
      <div className="blobs" aria-hidden><i /><i /><i /><i /></div>
      <div className="floaters" aria-hidden>
        <IconTile tint="orange" size={76}><FileTextFilled /></IconTile>
        <IconTile tint="pink" size={60}><AuditOutlined /></IconTile>
        <IconTile tint="purple" size={68}><ShoppingFilled /></IconTile>
        <IconTile tint="teal" size={64}><CarFilled /></IconTile>
        <IconTile tint="green" size={72}><AccountBookFilled /></IconTile>
        <IconTile tint="indigo" size={56}><AppstoreFilled /></IconTile>
      </div>
      <div className="login-card glass">
        <img className="login-icon" src={BASE + 'icon.svg'} alt="" />
        <h1>采购系统</h1>
        <p>申请、审批、下单、收货、付款，一处办完</p>
        <Form form={form} onFinish={onFinish} size="large">
          <Form.Item name="username" rules={[{ required: true, message: '请输入用户名' }]}>
            <Input autoFocus prefix={<UserOutlined />} placeholder="用户名" aria-label="用户名" autoComplete="username" />
          </Form.Item>
          <Form.Item name="password" rules={[{ required: true, message: '请输入密码' }]}>
            <Input.Password ref={password} prefix={<LockFilled />} placeholder="密码" aria-label="密码" autoComplete="current-password" />
          </Form.Item>
          <Button type="primary" htmlType="submit" block loading={busy}>登录</Button>
        </Form>
        <div className="demo">
          <span>本地演示账号，点一下填入用户名</span>
          <div>
            {DEMO.map(([name, role]) => (
              <button key={name} className={username === name ? 'on' : ''} title={name}
                onClick={() => { form.setFieldValue('username', name); password.current?.focus() }}>{role}</button>
            ))}
          </div>
        </div>
      </div>
    </div>
  )
}
