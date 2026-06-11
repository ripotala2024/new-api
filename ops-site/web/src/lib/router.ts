import type { RegisteredRouter } from '@tanstack/react-router';

/**
 * 全局 router 引用持有者。
 *
 * 用途：解耦 lib/http.ts 与 main.tsx 之间的循环引用——
 * - main.tsx：创建 router 后立即 `routerRef.current = router`
 * - http.ts：401/403 拦截器通过 `routerRef.current?.navigate(...)` 触发跳转
 *
 * 为何用 ref 容器：直接 `export let router` 需要消费方在使用时绑定到该模块的活引用，
 * 多文件互引入时 TS / bundler 可能把 router 当快照打包；ref 对象的属性读取永远走当前值。
 *
 * 类型用 RegisteredRouter：tanstack-router 通过 `declare module ... { interface Register }`
 * 把项目实际 router 类型注入到此别名，无需手填 5 个泛型参数即可拿到精确签名。
 */
export const routerRef: { current: RegisteredRouter | null } = { current: null };
