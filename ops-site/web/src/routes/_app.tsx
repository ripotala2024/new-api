import { createFileRoute, Outlet, redirect, useNavigate } from '@tanstack/react-router'
import { AppShell } from '@/components/layout/AppShell'
import { clearCredentials, hasAnyCredentialHint } from '@/lib/auth'
import { currentInternalPath } from '@/lib/session'

// 业务区统一布局（侧栏 + 顶栏）+ 路由级凭据预检。
//
// 预检只看本地是否存在凭据痕迹（自存令牌 / 主站会话镜像），完全没有时直接去登录页，
// 消除「先渲染页面骨架 → 数据请求 401 → 再被踢走」的闪屏；
// 凭据是否仍然有效依旧由后端逐请求校验（lib/http 的 401 统一处理兜底）。
export const Route = createFileRoute('/_app')({
  beforeLoad: () => {
    if (!hasAnyCredentialHint()) {
      throw redirect({ to: '/auth/login', search: { redirect: currentInternalPath() } })
    }
  },
  component: AppLayout,
})

function AppLayout() {
  const navigate = useNavigate()
  function handleLogout() {
    clearCredentials()
    navigate({ to: '/auth/login' })
  }
  return (
    <AppShell onLogout={handleLogout}>
      <Outlet />
    </AppShell>
  )
}
