import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// 两个入口：app 是 SPA 外壳（分析站视觉）；legacy 只产出旧 Feature 页面共享的
// 样式层，固定输出为 dist/tailwind.css，由 build.sh / Dockerfile 复制到
// internal/shell/server/static/tailwind.css。两者分开，SPA 的 token 与元素样式
// 才不会改变仍在 iframe 中的旧页面。
const legacyStyles = 'legacy-styles'

// 配置文件在 Node 中运行；项目未引入 @types/node，只声明用到的 process.env。
declare const process: { env: Record<string, string | undefined> }

// 本地开发：`npm run dev` 只提供 /app/，其余路径（登录、接口、旧页面）转发到运行中的
// ops-site（OPS_DEV_BACKEND，缺省 3002）。多个 dev server 并行时用 VITE_CACHE_DIR 隔开缓存。
const backend = process.env.OPS_DEV_BACKEND || 'http://127.0.0.1:3002'
const proxied = ['/login', '/logout', '/api', '/f', '/static', '/admin', '/_next']

export default defineConfig({
  base: '/app/',
  cacheDir: process.env.VITE_CACHE_DIR || 'node_modules/.vite',
  plugins: [react(), tailwindcss()],
  server: {
    port: Number(process.env.OPS_DEV_PORT || 5173),
    strictPort: true,
    proxy: Object.fromEntries(proxied.map((path) => [path, { target: backend, changeOrigin: false }])),
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    rollupOptions: {
      input: {
        app: 'index.html',
        [legacyStyles]: 'src/legacy-styles.ts',
      },
      output: {
        entryFileNames: (chunk) => (chunk.name === legacyStyles ? `${legacyStyles}.js` : 'assets/[name]-[hash].js'),
        assetFileNames: (asset) =>
          (asset.names ?? []).includes(`${legacyStyles}.css`) ? 'tailwind.css' : 'assets/[name]-[hash][extname]',
      },
    },
  },
})
