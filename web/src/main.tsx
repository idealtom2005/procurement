import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router-dom'
import { App as AntApp, ConfigProvider } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import dayjs from 'dayjs'
import 'dayjs/locale/zh-cn'
import { AuthProvider } from './auth'
import App from './App'
import { theme } from './theme'
import './styles.css'

dayjs.locale('zh-cn') // 只 import 不会生效，要设成当前语言，日期里才是"星期六"

// Modal.confirm、message.error 这种直接调用的弹窗不在下面的组件树里，拿不到主题，要在这里单独包一层
ConfigProvider.config({ holderRender: (children) => <ConfigProvider locale={zhCN} theme={theme} button={{ autoInsertSpace: false }}>{children}</ConfigProvider> })

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ConfigProvider locale={zhCN} theme={theme} button={{ autoInsertSpace: false }}>
      <AntApp>
        <BrowserRouter basename={import.meta.env.BASE_URL}>
          <AuthProvider>
            <App />
          </AuthProvider>
        </BrowserRouter>
      </AntApp>
    </ConfigProvider>
  </StrictMode>,
)
