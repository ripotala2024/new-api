import { createRouter } from '@tanstack/react-router'
import { routeTree } from './routeTree.gen'
import { BASE_PATH } from './lib/env'

// router 单例独立成模块：除 main.tsx 挂载外，lib/session.ts 的
// 401/403 统一跳转也需要在 React 组件外拿到同一实例做 SPA 导航。
export const router = createRouter({ routeTree, basepath: BASE_PATH })

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}
