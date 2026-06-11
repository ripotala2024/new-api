import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Activity, Link2, Bell, ShieldCheck } from 'lucide-react'
import { fetchCronRuns } from '@/features/cron/api'
import { usePortalLinksAdmin } from '@/api/portalLinks'
import { alertApi } from '@/features/alert/api'
import { BASE_PATH } from '@/lib/env'
import { StatCard } from '@/components/composite/StatCard'
import { PageHeader } from '@/components/composite/PageHeader'

export const Route = createFileRoute('/_app/dashboard/')({
  component: DashboardPage,
})

function DashboardPage() {
  return (
    <div>
      <PageHeader title="系统状态" subtitle="ops-site 自身健康概览（每 30 秒刷新）" />
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
        <CronCard />
        <PortalLinksCard />
        <AlertRulesCard />
        <HealthCard />
      </div>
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
  if (error) return <StatCard icon={Activity} label="Cron 最近 50 次" value="—" sub="加载失败" tone="warning" />
  const items = data?.data?.items ?? []
  const failed = items.filter((r) => r.status === 'failed').length
  const success = items.filter((r) => r.status === 'success').length
  return (
    <StatCard
      icon={Activity}
      label="Cron 最近 50 次"
      value={`${success}/${items.length}`}
      sub={failed === 0 ? '全部成功' : `${failed} 次失败`}
      tone={failed === 0 ? 'success' : 'warning'}
    />
  )
}

function PortalLinksCard() {
  const { data, isLoading, error } = usePortalLinksAdmin()
  if (isLoading) return <StatCard icon={Link2} label="Portal 链接" value="…" />
  if (error) return <StatCard icon={Link2} label="Portal 链接" value="—" sub="加载失败" tone="warning" />
  const links = data ?? []
  const enabled = links.filter((l) => l.enabled).length
  return (
    <StatCard
      icon={Link2}
      label="Portal 链接"
      value={enabled}
      sub={`共 ${links.length} 个，已启用 ${enabled}`}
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
  if (error) return <StatCard icon={Bell} label="告警规则" value="—" sub="加载失败" tone="warning" />
  const items = data?.items ?? []
  const enabled = items.filter((r) => r.enabled).length
  return (
    <StatCard
      icon={Bell}
      label="告警规则"
      value={enabled}
      sub={`共 ${items.length} 条，启用 ${enabled}`}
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
      sub={`mode=${data.data.mode} version=${data.data.version}`}
      tone="success"
    />
  )
}
