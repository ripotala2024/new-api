import { createFileRoute, useNavigate, useRouter } from '@tanstack/react-router'
import { ShieldAlert } from 'lucide-react'
import { clearCredentials, resolveUid } from '@/lib/auth'

export const Route = createFileRoute('/auth/forbidden')({
  component: ForbiddenPage,
})

function ForbiddenPage() {
  const navigate = useNavigate()
  const router = useRouter()
  const uid = resolveUid()

  // 换账号重登：清掉本地凭据，避免登录页静默探测又拿旧凭据「一键进入」
  function handleRelogin() {
    clearCredentials()
    navigate({ to: '/auth/login' })
  }

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-6">
      <div className="max-w-md w-full bg-white rounded-lg shadow-lg p-8 text-center">
        <ShieldAlert className="w-16 h-16 text-red-500 mx-auto mb-4" />
        <h1 className="text-2xl font-bold text-slate-900 mb-2">权限不足</h1>
        <p className="text-slate-600 mb-2">
          您需要管理员角色（role&gt;=10）才能访问 ops-site。
        </p>
        {uid && (
          <p className="text-sm text-slate-500 mb-6">
            当前身份：UID {uid}。请换用管理员账号的令牌登录，或联系系统管理员升级权限。
          </p>
        )}
        <div className="flex items-center justify-center gap-3">
          <button
            type="button"
            onClick={handleRelogin}
            className="px-4 py-2 bg-blue-600 text-white rounded-lg hover:bg-blue-700 transition-colors text-sm font-medium"
          >
            重新登录
          </button>
          <button
            type="button"
            onClick={() => router.history.back()}
            className="px-4 py-2 border border-slate-300 text-slate-600 rounded-lg hover:bg-slate-50 transition-colors text-sm font-medium"
          >
            返回上一页
          </button>
        </div>
      </div>
    </div>
  )
}
