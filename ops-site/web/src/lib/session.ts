import { BASE_PATH } from './env'

// 会话失效 / 权限不足时的统一跳转。
//
// 之前的实现是 notify + setTimeout(1.5s) + window.location.href 整页跳转：
// 丢 SPA 状态、等待期间用户还能继续点出更多失败请求、并发 401 会叠加多次跳转。
// 这里改为 router SPA 导航 + 模块级去重锁；「会话过期」的提示改由登录页
// 根据 ?reason=expired 渲染常驻横幅（替代一闪而过的 toast）。

// 浏览器地址 → 路由内部路径（剥掉 BASE_PATH），供 redirect 回跳参数使用。
// router.navigate 写入时会自动补回 basepath，这里若不剥会出现 /ops/ops/... 双前缀。
export function currentInternalPath(): string {
  const full = window.location.pathname + window.location.search
  if (full.startsWith(BASE_PATH)) {
    return full.slice(BASE_PATH.length) || '/'
  }
  return full
}

let redirecting = false

// router 用动态导入：避免 lib 层静态依赖 router → routeTree → 全部路由文件
// 的导入环（http.ts 被各路由的 api 模块引用，静态引会成环）。
export function redirectToLogin(reason: 'expired' = 'expired'): void {
  if (redirecting) return
  // 已在登录页时由登录页自行处理（探活请求的 401/403 不跳转）
  if (window.location.pathname.startsWith(`${BASE_PATH}/auth/login`)) return
  redirecting = true
  const search = { redirect: currentInternalPath(), reason }
  void import('@/router')
    .then(({ router }) => router.navigate({ to: '/auth/login', search }))
    .finally(() => {
      redirecting = false
    })
}

export function redirectToForbidden(): void {
  if (window.location.pathname.startsWith(`${BASE_PATH}/auth/`)) return
  void import('@/router').then(({ router }) => router.navigate({ to: '/auth/forbidden' }))
}
