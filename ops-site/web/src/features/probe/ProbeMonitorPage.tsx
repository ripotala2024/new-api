import { useMemo, useState } from 'react'
import { useApp } from '../../app/context'
import type { Route } from '../../app/route'
import { Btn, ErrorBanner, PageHeader, Panel, Select, Skeleton } from '../../components/ui'
import { getJSON } from '../../lib/api'
import { useRemote } from '../../lib/useRemote'

type Kind = 'intelligence' | 'availability'
type MonitorSite = { id: number; name: string; url: string; note?: string; enabled?: boolean }

function isIP(hostname: string) {
  return /^\d{1,3}(\.\d{1,3}){3}$/.test(hostname) || hostname.includes(':')
}

function frameSrc(site: MonitorSite, kind: Kind) {
  const target = new URL(site.url)
  const path = kind === 'availability' ? '/embed/availability' : '/embed'
  if (target.protocol === 'http:' && isIP(target.hostname)) {
    return `/f/datasource/monitor-proxy/${encodeURIComponent(site.id)}${path}`
  }
  target.pathname = path
  target.search = ''
  target.hash = ''
  return target.toString()
}

function matchesKind(site: MonitorSite, kind: Kind) {
  const text = `${site.name} ${site.note || ''} ${site.url}`.toLowerCase()
  return kind === 'availability' ? /(可用|availability|avail)/.test(text) : /(智力|质量|模型|intel|quality)/.test(text)
}

export function ProbeMonitorPage({ route }: { route: Route }) {
  const { navigate } = useApp()
  const kind: Kind = route.query.get('kind') === 'availability' ? 'availability' : 'intelligence'
  const sites = useRemote('monitor-sites', (signal) => getJSON<{ sites?: MonitorSite[] }>('/f/datasource/api/monitor-sites', { signal }))
  const enabledSites = (sites.data?.sites || []).filter((site) => site.enabled !== false)
  const candidates = useMemo(() => {
    const matched = enabledSites.filter((site) => matchesKind(site, kind))
    return matched.length ? matched : enabledSites
  }, [enabledSites, kind])
  const [selectedId, setSelectedId] = useState('')
  const selected = candidates.find((site) => String(site.id) === selectedId) || candidates[0]
  const selectedValue = selected ? String(selected.id) : ''
  const title = kind === 'availability' ? '可用性监测' : '智力监测'

  return (
    <>
      <PageHeader
        title={title}
        description="检测站由数据源设置中的监控站点登记表驱动；可在下拉框切换已登记的目标站点。"
        extra={
          <Btn size="sm" onClick={() => void sites.reload()}>
            刷新站点
          </Btn>
        }
      />
      <Panel bodyClassName="p-4">
        <div className="flex flex-wrap items-end gap-3">
          <Select
            label="目标站点"
            value={selectedValue}
            options={candidates.map((site) => [String(site.id), site.name] as const)}
            onChange={setSelectedId}
            className="min-w-[220px]"
            ariaLabel="选择监测目标站点"
            disabled={!candidates.length}
          />
          {selected && <a className="mb-2 text-sm text-accent hover:underline" href={frameSrc(selected, kind)} target="_blank" rel="noreferrer">↗ 新窗口打开</a>}
        </div>
      </Panel>
      <ErrorBanner message={sites.error} onRetry={() => void sites.reload()} />
      {sites.loading ? (
        <Panel bodyClassName="p-5"><Skeleton rows={4} /></Panel>
      ) : selected ? (
        <Panel className="min-h-[calc(100vh-16rem)] overflow-hidden" bodyClassName="h-[calc(100vh-16rem)] min-h-[600px]">
          <iframe title={`${selected.name} · ${title}`} src={frameSrc(selected, kind)} className="h-full min-h-[600px] w-full border-0 bg-[#f3f6fa]" referrerPolicy="no-referrer" />
        </Panel>
      ) : (
        <Panel bodyClassName="p-6 text-sm text-muted">
          尚未登记匹配的监测站点，请到「系统与运维 → 数据源设置 → 监控站点」新增并启用站点。
          <button type="button" className="ml-2 text-accent hover:underline" onClick={() => navigate('/f/datasource/#monitor-sites')}>去登记</button>
        </Panel>
      )}
    </>
  )
}
