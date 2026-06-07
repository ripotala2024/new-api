import path from 'path'
import { fileURLToPath } from 'url'
import { defineConfig, loadEnv } from '@rsbuild/core'
import { pluginReact } from '@rsbuild/plugin-react'
import { tanstackRouter } from '@tanstack/router-plugin/rspack'

const __dirname = path.dirname(fileURLToPath(import.meta.url))

export default defineConfig(({ envMode }) => {
  const env = loadEnv({ mode: envMode, prefixes: ['VITE_'] })
  const serverUrl =
    process.env.VITE_REACT_APP_SERVER_URL ||
    env.rawPublicVars.VITE_REACT_APP_SERVER_URL ||
    'http://localhost:3000'

  // 主站登录页地址（浏览器侧 401/403 跳转目标）。
  // dev: 主站前端在 5173；prod: 单端口 (3000/3001)，由 .env 覆盖。
  // 注：rsbuild 默认只把 PUBLIC_ 前缀变量注入 client，VITE_ 不会自动进 import.meta.env，
  // 必须经下方 source.define 显式注入，否则前端永远拿不到。
  const mainStationUrl =
    process.env.VITE_MAIN_STATION_URL ||
    env.rawPublicVars.VITE_MAIN_STATION_URL ||
    'http://localhost:5173'

  // ops-site 在主站域名下的挂载子路径（同域反代）。资源/路由/API 全部带此前缀，
  // 避免与主站 /static、/api 撞车。须与 nginx location 一致。
  const basePath =
    process.env.VITE_BASE_PATH ||
    env.rawPublicVars.VITE_BASE_PATH ||
    '/ops'

  const isProd = envMode === 'production'
  const devProxy = Object.fromEntries(
    (['/api', '/mj', '/pg'] as const).map((key) => [
      key,
      { target: serverUrl, changeOrigin: true },
    ]),
  ) as Record<string, { target: string; changeOrigin: boolean }>

  return {
    plugins: [pluginReact()],
    // Rsbuild 2: replaces deprecated `performance.chunkSplit` (RSPack 2 aligned)
    splitChunks: {
      preset: 'default',
      cacheGroups: {
        'vendor-react': {
          test: /node_modules[\\/](react|react-dom)[\\/]/,
          name: 'vendor-react',
          chunks: 'all',
          priority: 0,
          enforce: true,
        },
        'vendor-ui-primitives': {
          test: /node_modules[\\/](@base-ui|@radix-ui)[\\/]/,
          name: 'vendor-ui-primitives',
          chunks: 'all',
          priority: 0,
          enforce: true,
        },
        'vendor-tanstack': {
          test: /node_modules[\\/]@tanstack[\\/]/,
          name: 'vendor-tanstack',
          chunks: 'all',
          priority: 0,
          enforce: true,
        },
      },
    },
    source: {
      entry: {
        index: './src/main.tsx',
      },
      // rsbuild 默认仅注入 PUBLIC_ 前缀到 client；这里手动把主站地址 / 挂载子路径
      // 注入 import.meta.env.*，供 lib/env.ts 读取。
      define: {
        'import.meta.env.VITE_MAIN_STATION_URL': JSON.stringify(mainStationUrl),
        'import.meta.env.VITE_BASE_PATH': JSON.stringify(basePath),
      },
    },
    resolve: {
      alias: {
        '@': path.resolve(__dirname, './src'),
      },
    },
    html: {
      template: './index.html',
    },
    server: {
      host: '0.0.0.0',
      port: 3002,
      proxy: devProxy,
    },
    output: {
      // Production optimizations
      minify: isProd,
      target: 'web',
      // 资源 URL 前缀，与 basePath 一致：产物引用变成 /ops/static/...，
      // nginx 剥掉 /ops 前缀后转给 ops-site 后端（后端仍认 /static）。
      assetPrefix: basePath,
      distPath: {
        root: 'dist',
      },
      // Rely on Rsbuild default legalComments ("linked" → per-chunk *.LICENSE.txt) in all modes.
      // Do not set "none" in production: that strips minifier-preserved third-party notices and
      // extracted license files, which some distributions require for open-source compliance.
    },
    performance: {
      // Remove console in production
      removeConsole: isProd ? ['log'] : false,
      // Speed up repeated `rsbuild build` (local + CI when node_modules/.cache is preserved).
      // @see https://v2.rsbuild.dev/config/performance/build-cache
      buildCache: {
        cacheDigest: [process.env.VITE_REACT_APP_VERSION],
      },
    },
    tools: {
      rspack: {
        plugins: [
          tanstackRouter({
            target: 'react',
            // Dev: avoid per-route async chunks (reduces white flash on navigation + faster HMR feedback).
            // Prod: keep route-based code splitting.
            autoCodeSplitting: isProd,
          }),
        ],
      },
    },
  }
})
