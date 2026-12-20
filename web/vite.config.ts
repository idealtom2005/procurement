import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发时 npm run dev：页面在 5173，/app/api 转给本机 8080 的 Go 服务（和线上 nginx 做的事一样，所以页面里不用写后端地址）
export default defineConfig({
  base: '/app/', // 页面放在 /app/ 下：公网根地址是官网，系统是 /app/。改这里时 nginx.conf 和 Dockerfile 里的 /app 要一起改
  plugins: [react()],
  server: { proxy: { '/app/api': { target: 'http://127.0.0.1:8080', rewrite: (p) => p.replace('/app', '') } } },
  build: { chunkSizeWarningLimit: 2000 }, // antd + 图表打成一个 2MB 的包（gzip 后约 500KB），内部系统够用，不拆
})
