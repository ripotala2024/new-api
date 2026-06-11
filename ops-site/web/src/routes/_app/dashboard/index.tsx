import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Activity, Link2, Bell, ShieldCheck } from 'lucide-react'
import { fetchCronRuns } from '@/features/cron/api'
import { usePortalLinksAdmin } from '@/api/portalLinks'
import { alertApi } from '@/features/alert/api'
import { BASE_PATH } from '@/lib/env'

export const Route = createFileRoute('/_app/dashboard/')({
  component: DashboardPage,
})

function DashboardPage() {
  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold text-slate-900">数据看板</h1>
        <p className="text-sm text-slate-500 mt-1">系统健康概览（每 30 秒刷新）</p>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
        <CronCard />
        <PortalLinksCard />
        <AlertRulesCard />
        <HealthCard />
      </div>
    </div>
  )
}

function StatCard({
  icon: Icon,
  label,
  value,
  hint,
  tone = 'neutral',
}: {
  icon: React.ComponentType<{ className?: string }>
  label: string
  value: string | number
  hint?: string
  tone?: 'neutral' | 'success' | 'warning' | 'danger'
}) {
  const tones = {
    neutral: 'text-slate-700 bg-slate-50',
    success: 'text-green-700 bg-green-50',
    warning: 'text-amber-700 bg-amber-50',
    danger: 'text-red-700 bg-red-50',
  } as const
  return (
    <div className="rounded-lg border border-slate-200 bg-white p-4">
      <div className="flex items-center gap-2">
        <div className={`p-1.5 rounded ${tones[tone]}`}>
          <Icon className="w-4 h-4" />
        </div>
        <span className="text-xs font-medium text-slate-500">{label}</span>
      </div>
      <div className="mt-2 text-2xl font-bold text-slate-900">{value}</div>
      {hint && <div className="text-xs text-slate-500 mt-1">{hint}</div>}
    </div>
  )
}

function CronCard() {
  const { data, isLoading, error } = useQuery({
    queryKey: ['dashboard', 'cron-runs'],
    queryFn: () => fetchCronRuns(undefined, 50, 0),
    refetchInterval: 30_000,
  })
  if (isLoading) return <StatCard icon={Activity} label="Cron 最近 50 次" value="…" />
  if (error) return <StatCard icon={Activity} label="Cron 最近 50 次" value="—" hint="加载失败" tone="warning" />
  const items = data?.data?.items ?? []
  const failed = items.filter((r) => r.status === 'failed').length
  const success = items.filter((r) => r.status === 'success').length
  return (
    <StatCard
      icon={Activity}
      label="Cron 最近 50 次"
      value={`${success}/${items.length}`}
      hint={failed === 0 ? '全部成功' : `${failed} 次失败`}
      tone={failed === 0 ? 'success' : 'warning'}
    />
  )
}

function PortalLinksCard() {
  const { data, isLoading, error } = usePortalLinksAdmin()
  if (isLoading) return <StatCard icon={Link2} label="Portal 链接" value="…" />
  if (error) return <StatCard icon={Link2} label="Portal 链接" value="—" hint="加载失败" tone="warning" />
  const links = data ?? []
  const enabled = links.filter((l) => l.enabled).length
  return (
    <StatCard
      icon={Link2}
      label="Portal 链接"
      value={enabled}
      hint={`共 ${links.length} 个，已启用 ${enabled}`}
    />
  )
}

function AlertRulesCard() {
  const { data, isLoading, error } = useQuery({
    queryKey: ['dashboard', 'alert-rules'],
    queryFn: () => alertApi.list(),
    refetchInterval: 30_000,
  })
  if (isLoading) return <StatCard icon={Bell} label="告警规则" value="…" />
  if (error) return <StatCard icon={Bell} label="告警规则" value="—" hint="加载失败" tone="warning" />
  const items = data?.items ?? []
  const enabled = items.filter((r) => r.enabled).length
  return (
    <StatCard
      icon={Bell}
      label="告警规则"
      value={enabled}
      hint={`共 ${items.length} 条，启用 ${enabled}`}
    />
  )
}

function HealthCard() {
  const { data, isLoading } = useQuery({
    queryKey: ['dashboard', 'health'],
    queryFn: async () => {
      // /health 挂在 ops-site 根（/api/v1 之外），同域反代下必须带 BASE_PATH，
      // 否则裸 /health 会被 nginx 路由到主站。
      const r = await fetch(`${BASE_PATH}/health`)
      return r.ok ? (r.json() as Promise<{ data: { mode: string; version: string } }>) : null
    },
    refetchInterval: 30_000,
  })
  if (isLoading) return <StatCard icon={ShieldCheck} label="服务状态" value="…" />
  if (!data) return <StatCard icon={ShieldCheck} label="服务状态" value="离线" tone="danger" />
  return (
    <StatCard
      icon={ShieldCheck}
      label="服务状态"
      value="在线"
      hint={`mode=${data.data.mode} version=${data.data.version}`}
      tone="success"
    />
  )
}
