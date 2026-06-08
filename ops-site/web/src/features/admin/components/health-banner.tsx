import { useEffect, useState } from 'react'
import { X } from 'lucide-react'
import { http } from '@/lib/http'

interface HealthData {
  adminTokenHealthy: boolean
  lastFailReason: string
  lastFailAt: string | null
  source: string
  recentCronFailures: Array<{
    jobId: string
    status: string
    errMsg: string
    startedAt: string
  }>
}

export function HealthBanner() {
  const [health, setHealth] = useState<HealthData | null>(null)
  const [dismissed, setDismissed] = useState(false)

  useEffect(() => {
    const fetchHealth = async () => {
      try {
        const resp = await http.get('/admin/health')
        if (resp.data?.success && resp.data?.data) {
          setHealth(resp.data.data)

          // 检查是否已关闭过（通过 lastFailAt 比较）
          const lastFailAt = resp.data.data.lastFailAt
          if (lastFailAt) {
            const dismissedAt = localStorage.getItem('health_banner_dismissed_at')
            if (dismissedAt && dismissedAt >= lastFailAt) {
              setDismissed(true)
            } else {
              setDismissed(false)
            }
          }
        }
      } catch (err) {
        // 静默失败（可能未登录 / 网络错误）
      }
    }

    fetchHealth()
    const interval = setInterval(fetchHealth, 60000) // 60s 轮询
    return () => clearInterval(interval)
  }, [])

  const handleDismiss = () => {
    if (health?.lastFailAt) {
      localStorage.setItem('health_banner_dismissed_at', health.lastFailAt)
    } else {
      localStorage.setItem(
        'health_banner_dismissed_at',
        new Date().toISOString()
      )
    }
    setDismissed(true)
  }

  // 不渲染条件：未加载 / 健康 / 已关闭
  if (!health || health.adminTokenHealthy || dismissed) {
    return null
  }

  return (
    <div className="bg-red-50 border-l-4 border-red-500 p-4 flex items-start justify-between gap-4">
      <div className="flex-1">
        <p className="text-red-700 text-sm font-medium">
          后台凭据失效（{health.source}：{health.lastFailReason}）
        </p>
        <p className="text-red-600 text-xs mt-1">
          请管理员重新登录粘贴最新 token，或运行{' '}
          <code className="bg-red-100 px-1 py-0.5 rounded">
            ops-dev.sh refresh-token
          </code>
        </p>
        {health.recentCronFailures && health.recentCronFailures.length > 0 && (
          <p className="text-red-600 text-xs mt-2">
            最近失败：{health.recentCronFailures[0].jobId} -{' '}
            {health.recentCronFailures[0].errMsg} (
            {new Date(health.recentCronFailures[0].startedAt).toLocaleString()})
          </p>
        )}
      </div>
      <button
        onClick={handleDismiss}
        className="text-red-500 hover:text-red-700 transition-colors flex-shrink-0"
        aria-label="关闭"
      >
        <X className="w-5 h-5" />
      </button>
    </div>
  )
}
