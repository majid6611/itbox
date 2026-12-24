import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'

// In dev the browser talks to this server instead of the edge nginx, but
// installed feature modules (wiki, chat, phone) are only reachable through
// nginx's path routes. Those paths are sent there; everything else under
// /api is the core backend. Order matters: the first matching prefix wins.
const nginx = process.env.VITE_MODULES_PROXY_TARGET ?? 'http://nginx:80'
const viaNginx = { target: nginx, changeOrigin: false, ws: true }

export default defineConfig({
  plugins: [vue()],
  test: { setupFiles: ['./tests/unit/setup.ts'] },
  server: {
    host: true,
    port: 5173,
    proxy: {
      '/api/portal/wiki': viaNginx,
      '/api/portal/chat': viaNginx,
      '/api/portal/voip': viaNginx,
      '/api/wiki': viaNginx,
      '/api/voip': viaNginx,
      '/api': {
        target: process.env.VITE_API_PROXY_TARGET ?? 'http://backend:8080',
        changeOrigin: true,
      },
    },
  },
})
