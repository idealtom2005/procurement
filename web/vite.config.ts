import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发时 npm run dev：页面在 5173，/api 转给本机 8080 的 Go 服务（和线上 nginx 做的事一样，所以页面里不用写后端地址）
export default defineConfig({
  plugins: [react()],
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } },
  build: { chunkSizeWarningLimit: 2000 }, // antd + 图表打成一个 2MB 的包（gzip 后约 500KB），内部系统够用，不拆
})
