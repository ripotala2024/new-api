import { useState, useEffect } from 'react'
import { createFileRoute, useRouter } from '@tanstack/react-router'
import { KeyRound, User, Globe, LogIn, Eye, EyeOff, ArrowRight, TriangleAlert } from 'lucide-react'
import { http } from '@/lib/http'
import { notify } from '@/lib/notify'
import { BASE_PATH } from '@/lib/env'
import { saveCredentials, clearCredentials, resolveUid } from '@/lib/auth'

export const Route = createFileRoute('/auth/login')({
  component: LoginPage,
  validateSearch: (search: Record<string, unknown>): { redirect?: string; reason?: string } => ({
    redirect: typeof search.redirect === 'string' ? search.redirect : undefined,
    reason: typeof search.reason === 'string' ? search.reason : undefined,
  }),
})

// 轻量探活：命中 MainStationAuth，验证凭据有效且 role>=10。
// cron-jobs 是只读 GET，无副作用，适合做鉴权探针。
const PROBE_PATH = '/cron-jobs'

function LoginPage() {
  const router = useRouter()
  const { redirect, reason } = Route.useSearch()
  const target = redirect || '/dashboard'

  // 回跳地址可能携带查询串（筛选已进 URL，如 /channel?status=all）。
  // navigate({to}) 不解析内嵌查询串，统一走 history 层由 router 解析；
  // 强制补 BASE_PATH 前缀也顺带封死了外站 open-redirect。
  const enterApp = () => {
    const path = target.startsWith('/') ? target : `/${target}`
    router.history.push(`${BASE_PATH}${path}`)
  }

  const [token, setToken] = useState('')
  const [uid, setUid] = useState('')
  const [mainStationURL, setMainStationURL] = useState('')
  const [showToken, setShowToken] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [probing, setProbing] = useState(false)
  // 静默探测结果：当前浏览器是否已有可用会话（已存令牌仍有效 / 主站 cookie）
  const [sessionReady, setSessionReady] = useState(false)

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

  // uid 预填：主站 web 在同域写过 localStorage['user']（cookie 会话镜像），
  // 或上次令牌登录留下的 uid。仅填空白项，不覆盖手输。
  useEffect(() => {
    setUid((prev) => prev || resolveUid() || '')
  }, [])

  // 静默会话探测：带现有凭据（已存令牌或主站 cookie）探活一次，
  // 命中则在表单上方给「一键进入」横幅。未命中不展示任何东西，
  // 令牌表单始终常驻主位（本地调试连生产/预发主站依赖手输令牌）。
  // 会话过期跳回登录页（reason=expired）时不探测——刚被判失效，没必要再打一次。
  useEffect(() => {
    if (reason === 'expired') return
    let cancelled = false
    http
      .get(PROBE_PATH)
      .then(() => {
        if (!cancelled) setSessionReady(true)
      })
      .catch(() => {
        // 401/403/网络错误均静默：登录页拦截器不跳转，由用户走表单登录。
      })
    return () => {
      cancelled = true
    }
  }, [reason])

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
          // 同步失败不阻塞登录。说明影响：secret_store 未更新，
          // ops-site 重启后回落 .env 引导令牌，自动任务可能用旧凭据。
          const errMsg = (syncErr as { response?: { data?: { message?: string } } })?.response?.data?.message || '未知错误'
          notify.error(`凭据同步到 secret-store 失败（不影响本次登录，重启后自动任务可能仍用旧令牌）：${errMsg}`)
        }
      }

      enterApp()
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

  // cookie 回退：清掉本地令牌后直接探活。若浏览器已带主站 cookie，MainStationAuth 放行。
  // 适用于「本地存的令牌已失效但主站会话还在」的场景。
  async function handleCookieLogin() {
    setProbing(true)
    clearCredentials()
    try {
      await http.get(PROBE_PATH)
      notify.success('已通过主站会话登录')
      enterApp()
    } catch {
      // 拦截器已处理 401 提示
    } finally {
      setProbing(false)
    }
  }

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-6">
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

        {reason === 'expired' && (
          <div className="mb-4 flex items-start gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2.5 text-sm text-amber-800">
            <TriangleAlert className="mt-0.5 h-4 w-4 shrink-0" />
            <span>登录已失效，请重新登录。成功后将回到原页面。</span>
          </div>
        )}

        {sessionReady && (
          <button
            type="button"
            onClick={() => enterApp()}
            className="mb-4 flex w-full items-center justify-between rounded-lg border border-green-200 bg-green-50 px-3 py-2.5 text-sm text-green-800 transition-colors hover:border-green-400"
          >
            <span>检测到有效会话{resolveUid() ? `（UID ${resolveUid()}）` : ''}，可直接进入</span>
            <ArrowRight className="h-4 w-4" />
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
