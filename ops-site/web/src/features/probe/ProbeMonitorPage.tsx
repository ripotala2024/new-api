import { useMemo, useState } from 'react'
import { useApp } from '../../app/context'
import type { Route } from '../../app/route'
import { Icon } from '../../components/Icon'
import { Btn, ErrorBanner, Panel, Skeleton } from '../../components/ui'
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
  const { navigate, levelOf } = useApp()
  const canConfigSites = Boolean(levelOf('datasource-monitor-sites'))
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
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          {candidates.length > 0 && (
            <label className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-white px-2.5 py-1 text-xs">
              <span className="shrink-0 font-medium text-muted">目标站点</span>
              <select
                aria-label="选择监测目标站点"
                value={selectedValue}
                onChange={(event) => setSelectedId(event.target.value)}
                className="max-w-[180px] bg-transparent py-0.5 text-xs font-medium text-ink focus:outline-none sm:max-w-[220px]"
              >
                {candidates.map((site) => (
                  <option key={site.id} value={String(site.id)}>
                    {site.name}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {selected && (
            <a
              href={frameSrc(selected, kind)}
              target="_blank"
              rel="noreferrer"
              className="inline-flex shrink-0 items-center justify-center gap-1.5 rounded-lg border border-line bg-white px-2.5 py-1.5 text-xs font-medium whitespace-nowrap text-ink transition hover:bg-slate-50"
            >
              <Icon name="external" size={14} />
              新窗口
            </a>
          )}
          {canConfigSites && (
            <Btn size="sm" icon="settings" onClick={() => navigate('/f/datasource/#monitor-sites')}>
              配置站点
            </Btn>
          )}
          <Btn size="sm" icon="refresh" onClick={() => void sites.reload()}>
            刷新站点
          </Btn>
        </div>
      </div>
      <ErrorBanner message={sites.error} onRetry={() => void sites.reload()} />
      {sites.loading ? (
        <Panel bodyClassName="p-5">
          <Skeleton rows={4} />
        </Panel>
      ) : selected ? (
        <Panel className="min-h-[calc(100vh-9rem)] overflow-hidden" bodyClassName="h-[calc(100vh-9rem)] min-h-[600px]">
          <iframe title={`${selected.name} · ${title}`} src={frameSrc(selected, kind)} className="h-full min-h-[600px] w-full border-0 bg-[#f3f6fa]" referrerPolicy="no-referrer" />
        </Panel>
      ) : (
        <Panel bodyClassName="p-6 text-sm text-muted">
          尚未登记匹配的监测站点，请联系管理员或在「系统与运维 → 数据源设置 → 监控站点」新增并启用站点。
          {canConfigSites && (
            <button type="button" className="ml-2 text-accent hover:underline" onClick={() => navigate('/f/datasource/#monitor-sites')}>
              去登记
            </button>
          )}
        </Panel>
      )}
    </>
  )
}
