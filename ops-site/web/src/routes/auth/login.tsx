import { useState, useEffect } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { KeyRound, User, Globe, LogIn, Eye, EyeOff } from 'lucide-react'
import { http } from '@/lib/http'
import { notify } from '@/lib/notify'
import { saveCredentials, clearCredentials } from '@/lib/auth'
import { cn } from '@/lib/utils'

export const Route = createFileRoute('/auth/login')({
  component: LoginPage,
  validateSearch: (
    search: Record<string, unknown>,
  ): { redirect?: string; reason?: 'unauthenticated' | 'expired' } => ({
    redirect: typeof search.redirect === 'string' ? search.redirect : undefined,
    reason:
      search.reason === 'unauthenticated' || search.reason === 'expired'
        ? search.reason
        : undefined,
  }),
})

// 轻量探活：命中 MainStationAuth，验证凭据有效且 role>=10。
// cron-jobs 是只读 GET，无副作用，适合做鉴权探针。
const PROBE_PATH = '/cron-jobs'

export function LoginPage() {
  const navigate = useNavigate()
  const { redirect, reason } = Route.useSearch()
  const target = redirect || '/dashboard'

  const [token, setToken] = useState('')
  const [uid, setUid] = useState('')
  const [mainStationURL, setMainStationURL] = useState('')
  const [showToken, setShowToken] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [probing, setProbing] = useState(false)
  const [cookieSessionAvailable, setCookieSessionAvailable] = useState(false)

  // 静默 cookie 探活：进页即试 GET /user/self；命中显示绿色一键进入按钮。
  // 失败静默：登录页就当 cookie 不可用，不弹任何提示。
  useEffect(() => {
    let cancelled = false
    http
      .get('/user/self')
      .then((resp) => {
        if (cancelled) return
        if (resp?.data?.data?.id != null) {
          setCookieSessionAvailable(true)
        }
      })
      .catch(() => {
        // 静默失败
      })
    return () => {
      cancelled = true
    }
  }, [])

  // dev 模式预填：拉取后端 /dev/login-defaults，省去本地反复手输。
  // 非 dev 后端返回空字段，不覆盖。已手输的字段不被覆盖（仅填空白项）。
  useEffect(() => {
    let cancelled = false
    http
      .get('/dev/login-defaults')
      .then((resp) => {
        if (cancelled) return
        const d = resp.data?.data
        if (!d) return
        if (d.token) setToken((prev) => prev || d.token)
        if (d.uid) setUid((prev) => prev || d.uid)
        if (d.mainStationURL) setMainStationURL((prev) => prev || d.mainStationURL)
      })
      .catch(() => {
        // 端点不可用（非 dev / 老后端）静默忽略，登录页正常空白显示。
      })
    return () => {
      cancelled = true
    }
  }, [])

  // 令牌登录：写凭据 → 探活 → 成功跳转 / 失败回滚。
  async function handleTokenLogin(e: React.FormEvent) {
    e.preventDefault()
    if (!token.trim() || !uid.trim()) {
      notify.error('请填写管理员令牌和用户 ID')
      return
    }
    setSubmitting(true)
    saveCredentials(token.trim(), uid.trim(), mainStationURL.trim() || undefined)
    try {
      await http.get(PROBE_PATH)
      notify.success('登录成功')

      // 仅 uid=1 时同步 token 到 secret_store
      if (uid.trim() === '1') {
        try {
          const syncResp = await http.post('/admin/sync-mainstation-token', {
            token: token.trim(),
            userId: '1',
          })
          // synced=true 说明更新了；already_in_sync 静默
          if (syncResp.data?.synced === true) {
            // 可选：notify.info('凭据已同步')
          }
        } catch (syncErr) {
          // 同步失败不阻塞登录，仅提示
          const errMsg = (syncErr as { response?: { data?: { message?: string } } })?.response?.data?.message || '未知错误'
          notify.error('凭据同步失败：' + errMsg)
        }
      }

      navigate({ to: target })
    } catch (err) {
      // 登录页内拦截器对 401/403 静默返回（不跳转、不弹 notify），由这里统一处理：
      // 回滚刚写入的凭据并给出针对性提示。
      clearCredentials()
      const status = (err as { response?: { status?: number } })?.response?.status
      if (status === 403) {
        notify.error('该令牌对应账号不是管理员（需 role>=10）')
      } else if (status === 401) {
        notify.error('令牌无效或用户 ID 不匹配，请检查后重试')
      } else {
        notify.error('登录校验失败，请稍后重试')
      }
    } finally {
      setSubmitting(false)
    }
  }

  // cookie 回退：不写令牌，直接探活。若浏览器已带主站 cookie，MainStationAuth 放行。
  async function handleCookieLogin() {
    setProbing(true)
    clearCredentials()
    try {
      await http.get(PROBE_PATH)
      notify.success('已通过主站会话登录')
      navigate({ to: target })
    } catch {
      // 拦截器已处理 401 提示
    } finally {
      setProbing(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 bg-slate-50 flex items-center justify-center p-6">
      <div className="w-full max-w-md bg-white rounded-xl shadow-lg p-8">
        <div className="text-center mb-6">
          <div className="w-14 h-14 rounded-full bg-blue-50 flex items-center justify-center mx-auto mb-3">
            <LogIn className="w-7 h-7 text-blue-600" />
          </div>
          <h1 className="text-2xl font-bold text-slate-900">ops-site 登录</h1>
          <p className="text-sm text-slate-500 mt-1">
            粘贴主站管理员令牌进入运维门户
          </p>
        </div>

        {reason && (
          <div
            className={cn(
              'mb-4 rounded-md border px-3 py-2 text-sm',
              reason === 'expired'
                ? 'border-amber-200 bg-amber-50 text-amber-800'
                : 'border-blue-200 bg-blue-50 text-blue-800',
            )}
          >
            {reason === 'expired' ? '会话已过期，请重新登录。' : '未登录或会话不存在。'}
          </div>
        )}

        {cookieSessionAvailable && (
          <button
            type="button"
            onClick={() => navigate({ to: redirect || '/dashboard' })}
            className="mb-4 w-full rounded-md border border-emerald-200 bg-emerald-50 px-3 py-2 text-sm text-emerald-800 transition-colors hover:bg-emerald-100"
          >
            检测到主站会话，一键进入
          </button>
        )}

        <form onSubmit={handleTokenLogin} className="space-y-4">
          <div>
            <label className="block text-sm font-medium text-slate-700 mb-1">
              管理员令牌
            </label>
            <div className="relative">
              <KeyRound className="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-slate-400" />
              <input
                type={showToken ? 'text' : 'password'}
                value={token}
                onChange={(e) => setToken(e.target.value)}
                autoComplete="off"
                placeholder="主站 个人中心 → 安全设置 → 系统访问令牌"
                className="w-full pl-9 pr-10 py-2 border border-slate-300 rounded-lg focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none text-sm"
              />
              <button
                type="button"
                onClick={() => setShowToken((v) => !v)}
                aria-label={showToken ? '隐藏令牌' : '显示令牌'}
                className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 hover:text-slate-600 focus:outline-none"
              >
                {showToken ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
              </button>
            </div>
          </div>

          <div>
            <label className="block text-sm font-medium text-slate-700 mb-1">
              用户 ID
            </label>
            <div className="relative">
              <User className="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-slate-400" />
              <input
                type="text"
                inputMode="numeric"
                value={uid}
                onChange={(e) => setUid(e.target.value)}
                placeholder="主站个人中心可见的用户 ID"
                className="w-full pl-9 pr-3 py-2 border border-slate-300 rounded-lg focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none text-sm"
              />
            </div>
          </div>

          <div>
            <label className="block text-sm font-medium text-slate-700 mb-1">
              主站地址 <span className="text-slate-400 font-normal">（选填，仅独立调试）</span>
            </label>
            <div className="relative">
              <Globe className="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-slate-400" />
              <input
                type="text"
                value={mainStationURL}
                onChange={(e) => setMainStationURL(e.target.value)}
                placeholder="留空走同域反代"
                className="w-full pl-9 pr-3 py-2 border border-slate-300 rounded-lg focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none text-sm"
              />
            </div>
          </div>

          <button
            type="submit"
            disabled={submitting}
            className="w-full py-2 bg-blue-600 text-white rounded-lg hover:bg-blue-700 transition-colors disabled:opacity-60 disabled:cursor-not-allowed text-sm font-medium"
          >
            {submitting ? '校验中...' : '登录'}
          </button>
        </form>

        <div className="mt-4 pt-4 border-t border-slate-100 text-center">
          <button
            type="button"
            onClick={handleCookieLogin}
            disabled={probing}
            className="text-sm text-slate-500 hover:text-blue-600 transition-colors disabled:opacity-60"
          >
            {probing ? '检测中...' : '我已登录主站，直接进入'}
          </button>
        </div>
      </div>
    </div>
  )
}
