import { createFileRoute, redirect } from '@tanstack/react-router'

// 根路径无独立内容，统一落到系统状态页（与登录成功默认落点一致）。
export const Route = createFileRoute('/_app/')({
  beforeLoad: () => {
    throw redirect({ to: '/dashboard' })
  },
  component: () => null,
})
