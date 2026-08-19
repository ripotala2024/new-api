import path from 'path'
import { createRequire } from 'module'
import { fileURLToPath } from 'url'
import { defineConfig, loadEnv } from '@rsbuild/core'
import { pluginReact } from '@rsbuild/plugin-react'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const require = createRequire(import.meta.url)
const semiUiDir = path.resolve(
  path.dirname(require.resolve('@douyinfe/semi-ui')),
  '../..',
)
// semi-ui/semi-foundation 依赖 date-fns 2.x（需要 `_lib/*` 内部模块），而项目顶层
// 装的是 date-fns 4.x（已移除 `_lib`）。这里必须把 date-fns 别名固定到 semi 所用的
// 2.x 副本。不能写死 `semi-foundation/node_modules/date-fns` 相对路径：bun 采用
// `.bun/` 全局存储 + 扁平链接，该嵌套目录并不存在，会 fallback 到 4.x 而构建失败。
// 改用 require.resolve 从 semi-foundation 视角解析，兼容 bun / npm / yarn 各种布局。
// 用主入口解析定位包根：包的 `exports` 字段通常不暴露 `./package.json`，
// 直接 resolve package.json 会被 ERR_PACKAGE_PATH_NOT_EXPORTED 拒绝。
const packageRootOf = (entryFile: string, marker: string) => {
  let dir = path.dirname(entryFile)
  while (dir !== path.dirname(dir)) {
    if (path.basename(dir) === marker) return dir
    dir = path.dirname(dir)
  }
  return path.dirname(entryFile)
}
const semiFoundationDir = packageRootOf(
  require.resolve('@douyinfe/semi-foundation'),
  'semi-foundation',
)
const semiDateFnsDir = packageRootOf(
  require.resolve('date-fns', { paths: [semiFoundationDir] }),
  'date-fns',
)

// classic 依赖 @visactor/react-vchart 1.8.x（配套 vchart 1.8 / vrender 0.17）。
// 但 monorepo 里 default 主题依赖 vchart 2.x，bun 把 2.x 提升到顶层 node_modules，
// 导致图表子包被解析成 1.x 与 2.x 混装，进而在数据看板初始化 canvas 时崩溃
// （DefaultGlobal.createCanvas 读到 undefined）。这里把整套 @visactor 图表包
// 从 classic 的 react-vchart@1.8.x 视角解析，强制锁定到同一套 1.8/0.17 副本。
const reactVChartDir = packageRootOf(
  require.resolve('@visactor/react-vchart'),
  'react-vchart',
)
// 多数图表子包（vscale/vdataset/vutils-extension/vrender-components 等）是 vchart
// 的间接依赖，从 react-vchart 视角解析会上溯命中顶层 2.x。改以 vchart@1.8 为基点，
// 并把 react-vchart 目录一起纳入解析路径，确保整套锁到 1.8/0.17。
const vchartDir = packageRootOf(
  require.resolve('@visactor/vchart', { paths: [reactVChartDir] }),
  'vchart',
)
const visactorResolvePaths = [vchartDir, reactVChartDir]
// 需要统一版本的 @visactor 图表包（vrender-animate 仅 2.x 引入，1.8 链路不含它，故不锁）。
const visactorPkgs = [
  'vchart',
  'react-vchart',
  'vchart-semi-theme',
  'vchart-theme-utils',
  'vutils',
  'vutils-extension',
  'vscale',
  'vdataset',
  'vrender-core',
  'vrender-kits',
  'vrender-components',
  'vgrammar-core',
  'vgrammar-projection',
  'vgrammar-hierarchy',
  'vgrammar-sankey',
  'vgrammar-util',
  'vgrammar-wordcloud',
  'vgrammar-wordcloud-shape',
]
const visactorAlias: Record<string, string> = {
  // react-vchart 本身必须锁到 classic 自带的 1.8 副本；从 vchart 视角上溯会命中顶层 2.x。
  '@visactor/react-vchart': reactVChartDir,
}
for (const pkg of visactorPkgs) {
  if (pkg === 'react-vchart') continue
  try {
    const resolved = require.resolve(`@visactor/${pkg}`, {
      paths: visactorResolvePaths,
    })
    visactorAlias[`@visactor/${pkg}`] = packageRootOf(resolved, pkg)
  } catch {
    // 该包在 1.8 链路中不存在则跳过，保持默认解析。
  }
}

export default defineConfig(({ envMode }) => {
  const env = loadEnv({ mode: envMode, prefixes: ['VITE_'] })
  const appTitle = process.env.VITE_APP_TITLE || env.rawPublicVars.VITE_APP_TITLE || 'TokenAPI'
  const clientServerUrl =
    process.env.VITE_REACT_APP_SERVER_URL ||
    env.rawPublicVars.VITE_REACT_APP_SERVER_URL ||
    ''
  const proxyServerUrl =
    clientServerUrl ||
    'http://localhost:3000'
  const isProd = envMode === 'production'
  const devProxy = Object.fromEntries(
    (['/api', '/mj', '/pg'] as const).map((key) => [
      key,
      { target: proxyServerUrl, changeOrigin: true },
    ]),
  ) as Record<string, { target: string; changeOrigin: boolean }>

  return {
    plugins: [pluginReact()],
    source: {
      entry: {
        index: './src/index.jsx',
      },
      define: {
        'import.meta.env.VITE_REACT_APP_SERVER_URL': JSON.stringify(
          clientServerUrl,
        ),
      },
    },
    resolve: {
      alias: {
        '@': path.resolve(__dirname, './src'),
        '@douyinfe/semi-ui/dist/css/semi.css': path.resolve(
          semiUiDir,
          'dist/css/semi.css',
        ),
        'date-fns': semiDateFnsDir,
        ...visactorAlias,
      },
    },
    html: {
      template: './index.html',
      templateParameters: {
        appTitle,
      },
    },
    server: {
      host: '0.0.0.0',
      port: Number(process.env.PORT) || 5173,
      strictPort: true,
      // SPA 深链（/console/trace 等）回退到 index.html
      historyApiFallback: true,
      proxy: devProxy,
    },
    output: {
      minify: isProd,
      target: 'web',
      distPath: {
        root: 'dist',
      },
    },
    performance: {
      removeConsole: isProd ? ['log'] : false,
      buildCache: {
        cacheDigest: [process.env.VITE_REACT_APP_VERSION],
      },
    },
    tools: {
      rspack: {
        module: {
          rules: [
            {
              test: /src[\\/].*\.js$/,
              type: 'javascript/auto',
              use: [
                {
                  loader: 'builtin:swc-loader',
                  options: {
                    jsc: {
                      parser: {
                        syntax: 'ecmascript',
                        jsx: true,
                      },
                      transform: {
                        react: {
                          runtime: 'automatic',
                          development: !isProd,
                          refresh: !isProd,
                        },
                      },
                    },
                  },
                },
              ],
            },
          ],
        },
      },
    },
  }
})
