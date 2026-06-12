import { createFileRoute, Link, useNavigate, useRouter } from '@tanstack/react-router'
import { ShieldAlert, ArrowLeft, RefreshCw, Home } from 'lucide-react'
import { resolveAuthState, clearCredentials } from '@/lib/auth'

export const Route = createFileRoute('/auth/forbidden')({
  component: ForbiddenPage,
  validateSearch: (search: Record<string, unknown>): { attempted?: string } => ({
    attempted: typeof search.attempted === 'string' ? search.attempted : undefined,
  }),
})

export function ForbiddenPage() {
  const { attempted } = Route.useSearch()
  const navigate = useNavigate()
  const router = useRouter()
  const auth = resolveAuthState()

  function handleSwitchAccount() {
    clearCredentials()
    navigate({ to: '/auth/login' })
  }

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-6">
      <div className="max-w-md w-full bg-white rounded-lg shadow-lg p-8 text-center">
        <ShieldAlert className="w-16 h-16 text-red-500 mx-auto mb-4" aria-hidden="true" />
        <h1 className="text-2xl font-bold text-slate-900 mb-2">权限不足</h1>
        {auth.uid && auth.source ? (
          <p className="text-slate-600 mb-6">
            以 UID {auth.uid} ·{' '}
            {auth.source === 'token' ? '令牌登录' : 'cookie 会话'}
            {attempted ? <> 被拒访问 <code className="rounded bg-slate-100 px-1.5 py-0.5 text-sm">{attempted}</code></> : null}。
            <br />
            您需要管理员角色才能访问 ops-site。
          </p>
        ) : (
          <p className="text-slate-600 mb-6">
            您需要管理员角色才能访问 ops-site。
            <br />
            请使用管理员账号的令牌登录，或联系系统管理员升级权限。
          </p>
        )}
        <div className="flex flex-col gap-2 sm:flex-row sm:justify-center">
          <button
            type="button"
            onClick={() => router.history.back()}
            className="inline-flex items-center justify-center gap-1.5 rounded-md border border-slate-200 px-4 py-2 text-sm text-slate-700 transition-colors hover:bg-slate-50"
          >
            <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            返回上一页
          </button>
          <button
            type="button"
            onClick={handleSwitchAccount}
            className="inline-flex items-center justify-center gap-1.5 rounded-md bg-blue-600 px-4 py-2 text-sm text-white transition-colors hover:bg-blue-700"
          >
            <RefreshCw className="h-4 w-4" aria-hidden="true" />
            切换账号
          </button>
          <Link
            to="/"
            className="inline-flex items-center justify-center gap-1.5 rounded-md border border-slate-200 px-4 py-2 text-sm text-slate-700 transition-colors hover:bg-slate-50"
          >
            <Home className="h-4 w-4" aria-hidden="true" />
            回到首页
          </Link>
        </div>
      </div>
    </div>
  )
}
