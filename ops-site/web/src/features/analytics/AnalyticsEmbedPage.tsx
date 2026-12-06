import { useLayoutEffect, useMemo, useState } from 'react'
import { useAnalyticsFrames, type FramePage } from './useAnalyticsFrames'
import { useApp } from '../../app/context'
import { useNarrow } from '../../lib/useMediaQuery'
import type { Route } from '../../app/route'
import { Icon } from '../../components/Icon'
import { Badge, Btn, ErrorBanner, Panel, Skeleton } from '../../components/ui'
import { getJSON } from '../../lib/api'
import { useRemote } from '../../lib/useRemote'

type AnalyticsPageKey = FramePage

type StationSummary = {
  id: string
  name: string
  is_default?: boolean
  analytics_configured?: boolean
}

type StationsResponse = {
  stations?: StationSummary[]
  analytics_env_configured?: boolean
}

const pageTitles: Record<AnalyticsPageKey, string> = {
  overview: '经营总览',
  rank: '分类排行',
  bills: '账单中心',
  logs: '日志查询',
  'error-governance': '错误归因',
  'error-overview': '错误概览',
}

const STORAGE_KEY = 'ops.analytics.selectedStation'

function readSavedStation() {
  try {
    return window.sessionStorage.getItem(STORAGE_KEY) || ''
  } catch {
    return ''
  }
}

function writeSavedStation(id: string) {
  try {
    if (id) window.sessionStorage.setItem(STORAGE_KEY, id)
    else window.sessionStorage.removeItem(STORAGE_KEY)
  } catch {
    // 隐私模式下忽略存储失败
  }
}

function parsePageKey(raw: string | null): AnalyticsPageKey {
  if (raw === 'rank' || raw === 'bills' || raw === 'logs' || raw === 'error-governance' || raw === 'error-overview') return raw
  return 'overview'
}

export function AnalyticsEmbedPage({ route, active = true }: { route: Route; active?: boolean }) {
  const { navigate, levelOf, refreshToken, miniapp, me } = useApp()
  const canConfigOperate = Boolean(levelOf('datasource-operate'))
  const page = parsePageKey(route.query.get('page'))
  const compactOverview = useNarrow() && page === 'error-overview'
  const title = pageTitles[page]
  const stationsState = useRemote('analytics-stations', (signal) => getJSON<StationsResponse>('/api/stations', { signal }), { enabled: active })
  const stations = stationsState.data?.stations ?? []
  const envConfigured = Boolean(stationsState.data?.analytics_env_configured)

  const [selectedId, setSelectedId] = useState<string>(() => route.query.get('station') || readSavedStation())
  const requestedStation = active ? route.query.get('station') : null
  useLayoutEffect(() => { if (requestedStation) setSelectedId(requestedStation) }, [active, requestedStation])

  // 站点列表返回后确定有效默认选中：优先 URL/记忆值 -> 已配分析站的默认站 -> 首个已配分析站的站点 -> 默认站 -> 首个站点。
  const effectiveStation = useMemo(() => {
    if (!stations.length) return undefined
    const chosen = stations.find((st) => st.id === selectedId)
    if (chosen) return chosen
    const configuredDefault = stations.find((st) => st.is_default && st.analytics_configured)
    if (configuredDefault) return configuredDefault
    const firstConfigured = stations.find((st) => st.analytics_configured)
    if (firstConfigured) return firstConfigured
    return stations.find((st) => st.is_default) || stations[0]
  }, [stations, selectedId])

  const useEnvFallback = page !== 'error-governance' && page !== 'error-overview' && !effectiveStation?.analytics_configured && envConfigured && !stations.some((st) => st.analytics_configured)
  const canEmbed = Boolean(effectiveStation?.analytics_configured || useEnvFallback)

  const embedSrc = useMemo(() => {
    if (!canEmbed) return ''
    const params = new URLSearchParams({ page })
    if (effectiveStation?.analytics_configured) params.set('station', effectiveStation.id)
    return `/analytics/embed?${params.toString()}`
  }, [canEmbed, effectiveStation, page])

  const pool = useAnalyticsFrames({ scope: embedSrc, page, title: `${effectiveStation?.name ?? '分析站'} · ${title}`, active, refreshToken, permitted: p => (p==='error-governance'||p==='error-overview') ? me?.is_super_admin===true && levelOf('analytics-error-governance')==='write' : Boolean(levelOf('analytics-' + p)) })
  const current = pool.activeFrame
  const frameLoading = pool.checking && !current || current?.state === 'loading' && !current.loadedAt || current?.state === 'expired'

  function handleSelectStation(nextId: string) {
    setSelectedId(nextId)
    writeSavedStation(nextId)
  }

  return (
    <>
      <div className={miniapp ? 'ding-miniapp-analytics-toolbar' : 'flex flex-wrap items-center justify-between gap-2'}>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {stations.length > 0 && (
            <label className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-white px-2.5 py-1 text-xs">
              <span className="shrink-0 font-medium text-muted">运营站点</span>
              <select
                aria-label="选择分析站对应的运营站点"
                value={effectiveStation?.id ?? ''}
                onChange={(event) => handleSelectStation(event.target.value)}
                className="max-w-[180px] bg-transparent py-0.5 text-xs font-medium text-ink focus:outline-none sm:max-w-[220px]"
              >
                {stations.map((st) => (
                  <option key={st.id} value={st.id}>
                    {st.analytics_configured ? st.name : `${st.name}（未配置）`}
                  </option>
                ))}
              </select>
            </label>
          )}
          {effectiveStation ? (
            effectiveStation.analytics_configured ? (
              <Badge tone="good">已连接</Badge>
            ) : useEnvFallback ? (
              <Badge tone="info">全局分析站</Badge>
            ) : (
              <Badge tone="warn">未配置分析站</Badge>
            )
          ) : envConfigured ? (
            <Badge tone="info">全局分析站</Badge>
          ) : null}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {!miniapp && canEmbed && (
            <a
              href={embedSrc}
              target="_blank"
              rel="noreferrer"
              className="inline-flex shrink-0 items-center justify-center gap-1.5 rounded-lg border border-line bg-white px-2.5 py-1.5 text-xs font-medium whitespace-nowrap text-ink transition hover:bg-slate-50"
            >
              <Icon name="external" size={14} />
              新窗口
            </a>
          )}
          {!miniapp && canConfigOperate && (
            <Btn size="sm" icon="settings" onClick={() => navigate('/f/datasource/#operate')}>
              配置分析站
            </Btn>
          )}
          <Btn
            size="sm"
            icon="refresh"
            onClick={() => {
              void stationsState.reload()
              pool.reissue()
            }}
          >
            {miniapp ? '刷新' : '重新签发'}
          </Btn>
        </div>
      </div>

      <ErrorBanner message={stationsState.error} onRetry={() => void stationsState.reload()} />
      <ErrorBanner message={pool.error} onRetry={pool.reissue} />

      {stationsState.loading && !stationsState.data && <Panel bodyClassName="p-5"><Skeleton rows={4} /></Panel>}
      {/* Keep the container and each keyed iframe mounted across navigation.
          Inactive entries are invisible and get an explicit sleep message. */}
      <div hidden={!canEmbed || !active} data-testid="analytics-frame-pool" className={miniapp ? 'ding-miniapp-frame-pool' : undefined}>
        <Panel className={miniapp ? 'ding-miniapp-analytics-panel relative overflow-hidden' : compactOverview ? 'relative overflow-hidden' : 'relative min-h-[calc(100vh-9rem)] overflow-hidden'} bodyClassName={miniapp ? 'ding-miniapp-analytics-body' : compactOverview ? 'h-[calc(100dvh-14rem)] min-h-[280px]' : 'h-[calc(100vh-9rem)] min-h-[600px]'}>
          {frameLoading && (
            <div className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center bg-white/85 text-sm text-muted">
              <span className="mr-2 size-4 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
              {current?.state === 'expired' ? '分析站会话已过期，正在重新签发…' : '正在连接分析站…'}
            </div>
          )}
          {!current && !frameLoading && <p className="p-6 text-sm text-muted">请重新签发分析站连接。</p>}
          {current?.state === 'failed' && <div role="status" className="absolute inset-x-0 top-0 z-10 border-b border-amber-200 bg-amber-50 px-4 py-2 text-xs text-amber-800">分析站会话连接失败，请使用「重新签发」。</div>}
          {pool.entries.map(frame => (
            <iframe
              key={frame.id}
              ref={el => pool.bind(frame.id, el)}
              title={frame.title}
              src={frame.src}
              onLoad={() => pool.loaded(frame.id)}
              data-testid="analytics-cached-frame"
              data-frame-state={frame.state}
              aria-hidden={current?.id !== frame.id}
              tabIndex={current?.id === frame.id ? 0 : -1}
              style={{ display: current?.id === frame.id ? 'block' : 'none' }}
              className={miniapp ? 'h-full min-h-0 w-full border-0 bg-[#f3f6fa]' : compactOverview ? 'h-full min-h-0 w-full border-0 bg-[#f3f6fa]' : 'h-full min-h-[600px] w-full border-0 bg-[#f3f6fa]'}
              referrerPolicy="no-referrer"
            />
          ))}
        </Panel>
      </div>
      {!stationsState.loading && !canEmbed && (
        <Panel bodyClassName="p-6">
          <div className="space-y-3 text-sm">
            <div className="font-semibold text-ink">
              {effectiveStation
                ? `站点「${effectiveStation.name}」尚未配置分析站嵌入地址或管理员凭据`
                : '尚未配置可用的分析站嵌入参数'}
            </div>
            <p className="text-muted">
              {(page === 'error-governance'||page === 'error-overview') && '错误归因必须明确绑定运营站点，不能使用全局地址兜底。'}请前往「系统与运维 → 数据源设置 → 运营站点」编辑该站点，填写对应分析站的 HTTPS 根地址（如{' '}
              <code className="rounded bg-slate-100 px-1.5 py-0.5 text-xs">https://analytics.example.com</code>
              ）；分析站 v2 嵌入协议会自动复用该站点的管理员 SK 与 UID 签发会话。
            </p>
            {canConfigOperate && (
              <div>
                <Btn variant="primary" size="sm" onClick={() => navigate('/f/datasource/#operate')}>
                  前往运营站点配置
                </Btn>
              </div>
            )}
          </div>
        </Panel>
      )}
    </>
  )
}
