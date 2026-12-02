import { useMemo, useState } from 'react'
import { DataTable, type Column } from '../../components/DataTable'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, FilterBar, Input, Pager, Select, type SelectOption, type Tone } from '../../components/ui'
import { getJSON, withQuery } from '../../lib/api'
import { formatDateTimeSeconds } from '../../lib/format'
import { useRemote } from '../../lib/useRemote'
import { ADMIN_API, type AuditEntry, type AuditResponse, type FeaturesResponse } from './types'

const PAGE_SIZE = 50

type TimeRange = '' | '24h' | '7d' | '30d'

const RANGE_OPTIONS: ReadonlyArray<SelectOption> = [
  ['', '全部时间'],
  ['24h', '近 24 小时'],
  ['7d', '近 7 天'],
  ['30d', '近 30 天'],
]

const RANGE_SECONDS: Record<Exclude<TimeRange, ''>, number> = {
  '24h': 24 * 3600,
  '7d': 7 * 24 * 3600,
  '30d': 30 * 24 * 3600,
}

type AuditFilterForm = {
  username: string
  feature: string
  range: TimeRange
}

type AuditQuery = AuditFilterForm & {
  page: number
  seq: number
}

const EMPTY_FORM: AuditFilterForm = { username: '', feature: '', range: '' }

function methodTone(method: string): Tone {
  const upper = method.toUpperCase()
  if (upper === 'DELETE') return 'bad'
  if (upper === 'POST' || upper === 'PUT' || upper === 'PATCH') return 'warn'
  return 'neutral'
}

function statusTone(code: number): Tone {
  if (code >= 200 && code < 300) return 'good'
  if (code >= 400 && code < 500) return 'warn'
  if (code >= 500) return 'bad'
  return 'neutral'
}

function formatAuditDetail(raw: string): { summary: string; pretty: string } | null {
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>
    const pretty = JSON.stringify(parsed, null, 2)
    if (
      parsed &&
      typeof parsed === 'object' &&
      typeof parsed.token_name === 'string' &&
      parsed.token_name &&
      parsed.delta_amount !== undefined
    ) {
      const deltaQuota = typeof parsed.delta_quota === 'number' ? parsed.delta_quota : undefined
      const deltaAmountNum = Number(parsed.delta_amount)
      const sign =
        deltaQuota !== undefined
          ? deltaQuota >= 0
            ? '+'
            : deltaAmountNum > 0
              ? '-'
              : ''
          : ''
      const currency = typeof parsed.currency === 'string' && parsed.currency ? ` ${parsed.currency}` : ''
      return {
        summary: `${parsed.token_name} ${sign}${String(parsed.delta_amount)}${currency}`,
        pretty,
      }
    }
    return {
      summary: raw.length > 40 ? `${raw.slice(0, 40)}…` : raw,
      pretty,
    }
  } catch {
    return {
      summary: raw.length > 40 ? `${raw.slice(0, 40)}…` : raw,
      pretty: raw,
    }
  }
}

export function AuditTab() {
  const [form, setForm] = useState<AuditFilterForm>(EMPTY_FORM)
  const [query, setQuery] = useState<AuditQuery>({ ...EMPTY_FORM, page: 1, seq: 0 })
  const [detailEntry, setDetailEntry] = useState<AuditEntry | null>(null)

  const featuresRemote = useRemote('admin-audit-features', (signal) =>
    getJSON<FeaturesResponse>(`${ADMIN_API}/features`, { signal }).then((res) => res.features ?? []),
  )
  const features = featuresRemote.data ?? []

  const featureTitleById = useMemo(() => {
    const map = new Map<string, string>()
    for (const f of features) map.set(f.id, f.title)
    return map
  }, [features])

  const remoteKey = `admin-audit:${query.username}:${query.feature}:${query.range}:${query.page}:${query.seq}`
  const remote = useRemote(remoteKey, (signal) => {
    const since = query.range ? Math.floor(Date.now() / 1000) - RANGE_SECONDS[query.range] : undefined
    // 多拉 1 条判断是否存在下一页（后端不返回 total）。
    const url = withQuery(`${ADMIN_API}/audit`, {
      limit: PAGE_SIZE + 1,
      offset: (query.page - 1) * PAGE_SIZE,
      username: query.username || undefined,
      feature: query.feature || undefined,
      since,
    })
    return getJSON<AuditResponse>(url, { signal }).then((res) => res.entries ?? [])
  })

  const rawEntries = remote.data ?? []
  const hasMore = rawEntries.length > PAGE_SIZE
  const rows = hasMore ? rawEntries.slice(0, PAGE_SIZE) : rawEntries

  function applySearch(nextRange?: TimeRange) {
    const range = nextRange ?? form.range
    setQuery((prev) => ({
      username: form.username.trim(),
      feature: form.feature.trim(),
      range,
      page: 1,
      seq: prev.seq + 1,
    }))
  }

  function clearFilters() {
    setForm(EMPTY_FORM)
    setQuery((prev) => ({ ...EMPTY_FORM, page: 1, seq: prev.seq + 1 }))
  }

  const columns: Column<AuditEntry>[] = [
    {
      key: 'TS',
      title: '时间',
      mobile: 'secondary',
      render: (row) => <span className="text-xs whitespace-nowrap">{formatDateTimeSeconds(row.TS)}</span>,
    },
    {
      key: 'Username',
      title: '用户',
      mobile: 'primary',
      render: (row) => {
        const real = row.RealName?.trim()
        if (!real) return <span className="font-medium text-ink">{row.Username || '—'}</span>
        return (
          <div className="leading-tight">
            <div className="font-medium text-ink">{real}</div>
            <div className="font-mono text-[11px] text-muted">{row.Username}</div>
          </div>
        )
      },
    },
    {
      key: 'FeatureID',
      title: '功能',
      mobile: 'secondary',
      render: (row) => {
        if (!row.FeatureID) return '—'
        const title = featureTitleById.get(row.FeatureID)
        return (
          <span title={title ? `${title} (${row.FeatureID})` : row.FeatureID} className="inline-flex items-center gap-1">
            <span className="font-mono text-xs">{row.FeatureID}</span>
            {title && <span className="text-xs text-muted">· {title}</span>}
          </span>
        )
      },
    },
    {
      key: 'Method',
      title: '方法',
      mobile: 'secondary',
      render: (row) => <Badge tone={methodTone(row.Method)}>{row.Method}</Badge>,
    },
    {
      key: 'Path',
      title: '路径',
      wrap: true,
      render: (row) => <span className="font-mono text-xs break-all text-slate-700">{row.Path}</span>,
    },
    {
      key: 'Station',
      title: '站点',
      render: (row) => row.Station || '—',
    },
    {
      key: 'StatusCode',
      title: '状态码',
      mobile: 'secondary',
      render: (row) => <Badge tone={statusTone(row.StatusCode)}>{row.StatusCode}</Badge>,
    },
    {
      key: 'Detail',
      title: '详情',
      wrap: true,
      render: (row) => {
        const formatted = formatAuditDetail(row.Detail)
        if (!formatted) return <span className="text-muted">—</span>
        return (
          <button
            type="button"
            title={row.Detail}
            onClick={() => setDetailEntry(row)}
            className="text-left text-xs text-slate-700 hover:text-accent hover:underline"
          >
            {formatted.summary}
          </button>
        )
      },
    },
  ]

  const detailFormatted = detailEntry ? formatAuditDetail(detailEntry.Detail) : null

  return (
    <div className="space-y-4">
      <FilterBar
        actions={
          <>
            <Btn variant="primary" icon="search" onClick={() => applySearch()}>
              查询
            </Btn>
            <Btn onClick={clearFilters}>清空</Btn>
          </>
        }
      >
        <Input
          label="用户名"
          value={form.username}
          placeholder="精确匹配用户名"
          onChange={(v) => setForm((f) => ({ ...f, username: v }))}
          onEnter={() => applySearch()}
        />
        <Input
          label="功能 ID"
          value={form.feature}
          placeholder="如 channel / datasource"
          list="admin-audit-feature-list"
          onChange={(v) => setForm((f) => ({ ...f, feature: v }))}
          onEnter={() => applySearch()}
        />
        <Select
          label="时间范围"
          value={form.range}
          options={RANGE_OPTIONS}
          onChange={(v) => {
            const next = v as TimeRange
            setForm((f) => ({ ...f, range: next }))
            applySearch(next)
          }}
        />
      </FilterBar>

      <datalist id="admin-audit-feature-list">
        {features.map((f) => (
          <option key={f.id} value={f.id}>
            {f.title}
          </option>
        ))}
      </datalist>

      <ErrorBanner message={remote.error} onRetry={() => void remote.reload()} />

      <DataTable
        title="审计日志"
        showCount={false}
        rows={rows}
        columns={columns}
        rowKey={(row, index) => `${row.TS}-${row.Username}-${row.Path}-${index}`}
        loading={remote.loading}
        empty="暂无记录"
        extra={
          <Btn size="sm" icon="refresh" onClick={() => void remote.reload()} disabled={remote.refreshing}>
            刷新
          </Btn>
        }
        footer={
          (rows.length > 0 || query.page > 1) && (
            <div className="border-t border-line">
              <Pager
                page={query.page}
                pageSize={PAGE_SIZE}
                hasMore={hasMore}
                disabled={remote.loading || remote.refreshing}
                onChange={(nextPage) => setQuery((prev) => ({ ...prev, page: nextPage }))}
              />
            </div>
          )
        }
      />

      {detailEntry && (
        <Modal title="审计详情" onClose={() => setDetailEntry(null)} mode="display" size="md">
          <div className="space-y-4">
            <dl className="grid grid-cols-2 gap-x-4 gap-y-2 rounded-lg border border-line bg-slate-50/70 p-3 text-xs sm:grid-cols-3">
              <div>
                <dt className="text-muted">时间</dt>
                <dd className="mt-0.5 font-medium text-ink">{formatDateTimeSeconds(detailEntry.TS)}</dd>
              </div>
              <div>
                <dt className="text-muted">用户</dt>
                <dd className="mt-0.5 font-medium text-ink">
                  {detailEntry.RealName?.trim()
                    ? `${detailEntry.RealName}（${detailEntry.Username}）`
                    : detailEntry.Username || '—'}
                </dd>
              </div>
              <div>
                <dt className="text-muted">功能</dt>
                <dd className="mt-0.5 font-mono text-ink">{detailEntry.FeatureID || '—'}</dd>
              </div>
              <div>
                <dt className="text-muted">方法 / 状态码</dt>
                <dd className="mt-0.5 font-mono text-ink">
                  {detailEntry.Method} · {detailEntry.StatusCode}
                </dd>
              </div>
              <div>
                <dt className="text-muted">站点</dt>
                <dd className="mt-0.5 text-ink">{detailEntry.Station || '—'}</dd>
              </div>
              <div className="col-span-2 sm:col-span-3">
                <dt className="text-muted">路径</dt>
                <dd className="mt-0.5 font-mono break-all text-ink">{detailEntry.Path}</dd>
              </div>
            </dl>
            <div>
              <div className="mb-1.5 text-xs font-medium text-muted">操作详情</div>
              <pre className="max-h-80 overflow-auto rounded-lg border border-line bg-slate-900 p-3 font-mono text-xs leading-relaxed text-slate-100">
                {detailFormatted?.pretty ?? detailEntry.Detail}
              </pre>
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}
