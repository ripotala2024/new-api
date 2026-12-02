import { useCallback, useEffect, useMemo, useState } from 'react'
import { useApp } from '../../app/context'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, Select, Switch } from '../../components/ui'
import { describeError, getJSON, sendJSON } from '../../lib/api'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import { READONLY_TITLE, type LinkedAuthState, type LinkedSiteItem } from './types'

const API = '/f/datasource/api/linked'

const STORAGE_AUTH_KEY_RE =
  /(?:^|[_-])(adminapikey|apikey|api_key|access_token|auth_token|id_token|refresh_token|session_token|token|jwt|auth|session|user|uid|secret|credential)(?:$|[_-])/i
const STORAGE_PREF_KEY_RE =
  /(?:^|[_-])(theme|lang|locale|i18n|sidebar|view|pagesize|privacy|mode|collapsed|palette|font|layout|sort|filter)(?:$|[_-])/i
const EMPTY_STORAGE_VALUES = new Set(['', 'null', 'undefined', 'false', '{}', '[]', '""'])

function storagePrefixForSite(siteId: number): string {
  return `__p${siteId}_`
}

// 检查指定关联站点是否在反代命名空间 Storage 中保存了有效登录凭据（兼容 JPV 等走 localStorage + Header 鉴权的站点）。
function detectLocalStorageSession(siteId: number): boolean {
  const prefix = storagePrefixForSite(siteId)
  const stores: Storage[] = []
  try {
    if (typeof window !== 'undefined' && window.localStorage) stores.push(window.localStorage)
  } catch {
    // 隐私模式或禁用存储时跳过
  }
  try {
    if (typeof window !== 'undefined' && window.sessionStorage) stores.push(window.sessionStorage)
  } catch {
    // 隐私模式或禁用存储时跳过
  }
  for (const store of stores) {
    for (let i = 0; i < store.length; i++) {
      const fullKey = store.key(i)
      if (!fullKey || !fullKey.startsWith(prefix)) continue
      const rawKey = fullKey.slice(prefix.length)
      if (!rawKey || STORAGE_PREF_KEY_RE.test(rawKey) || !STORAGE_AUTH_KEY_RE.test(rawKey)) continue
      const val = (store.getItem(fullKey) ?? '').trim()
      if (!EMPTY_STORAGE_VALUES.has(val.toLowerCase())) return true
    }
  }
  return false
}

// 清除指定关联站点在反代命名空间下的全部 localStorage / sessionStorage 键值。
function clearLocalStorageSession(siteId: number): number {
  const prefix = storagePrefixForSite(siteId)
  let removed = 0
  const stores: Storage[] = []
  try {
    if (typeof window !== 'undefined' && window.localStorage) stores.push(window.localStorage)
  } catch {
    // ignore
  }
  try {
    if (typeof window !== 'undefined' && window.sessionStorage) stores.push(window.sessionStorage)
  } catch {
    // ignore
  }
  for (const store of stores) {
    const matched: string[] = []
    for (let i = 0; i < store.length; i++) {
      const k = store.key(i)
      if (k && k.startsWith(prefix)) matched.push(k)
    }
    for (const k of matched) {
      store.removeItem(k)
      removed++
    }
  }
  return removed
}

const REGION_OPTIONS = [
  ['', '（未标注）'],
  ['北京', '北京'],
  ['新加坡', '新加坡'],
  ['东京', '东京'],
  ['弗吉尼亚', '弗吉尼亚'],
] as const

type LinkedForm = {
  id: number
  name: string
  url: string
  region: string
  icon: string
  sort: string
  enabled: boolean
}

function emptyForm(): LinkedForm {
  return { id: 0, name: '', url: '', region: '', icon: '', sort: '0', enabled: true }
}

export function LinkedTab({ category, canWrite }: { category: 'linked' | 'ops'; canWrite: boolean }) {
  const { levelOf } = useApp()
  const { toast, confirm } = useFeedback()
  const isOps = category === 'ops'
  const title = isOps ? '运维系统站点' : '关联系统站点'
  const subtitle = isOps
    ? '运维系统站点维护（Kuboard / WAF 等运维中心），供运维中心承载页展示；仅存名称/URL/图标/区域/排序/状态，无凭据'
    : '关联系统站点维护，供顶栏关联系统 TAB 内嵌导航；仅存名称/URL/图标/区域/排序/状态，无凭据'

  const [authStates, setAuthStates] = useState<Record<number, LinkedAuthState>>({})
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<LinkedSiteItem | null>(null)
  const [form, setForm] = useState<LinkedForm>(emptyForm)
  const [formError, setFormError] = useState('')
  const saveSub = useSubmitting()

  const listURL = isOps ? `${API}/sites?category=ops&scope=manage` : `${API}/sites?category=linked&scope=manage`
  const remote = useRemote(`datasource-linked-${category}`, (signal) =>
    getJSON<{ sites?: LinkedSiteItem[] }>(listURL, { signal }).then((res) => res.sites ?? []),
  )

  const rows = useMemo(
    () => [...(remote.data ?? [])].sort((a, b) => (a.sort || 0) - (b.sort || 0) || a.id - b.id),
    [remote.data],
  )

  const loadAuthStates = useCallback(
    async (sites: LinkedSiteItem[], signal?: AbortSignal) => {
      if (isOps || !sites.length) {
        setAuthStates({})
        return
      }
      const pairs = await Promise.all(
        sites.map(async (site): Promise<readonly [number, LinkedAuthState]> => {
          try {
            const res = await fetch(`/f/datasource/proxy/${encodeURIComponent(site.id)}/__ops/auth-status`, {
              credentials: 'same-origin',
              cache: 'no-store',
              signal,
            })
            if (!res.ok) return [site.id, { error: true }]
            const state = (await res.json()) as LinkedAuthState
            if (state.proxyable && !state.has_session && detectLocalStorageSession(site.id)) {
              return [site.id, { ...state, has_session: true, storage_session: true }]
            }
            return [site.id, state]
          } catch {
            return [site.id, { error: true }]
          }
        }),
      )
      if (signal?.aborted) return
      const next: Record<number, LinkedAuthState> = {}
      for (const [id, state] of pairs) next[id] = state
      setAuthStates(next)
    },
    [isOps],
  )

  useEffect(() => {
    if (isOps) return
    const controller = new AbortController()
    void loadAuthStates(rows, controller.signal)
    return () => controller.abort()
  }, [isOps, rows, loadAuthStates])

  function openAdd() {
    setEditing(null)
    setForm(emptyForm())
    setFormError('')
    setModalOpen(true)
  }

  function openEdit(site: LinkedSiteItem) {
    setEditing(site)
    setForm({
      id: site.id,
      name: site.name,
      url: site.url,
      region: site.region || '',
      icon: site.icon || '',
      sort: String(site.sort ?? 0),
      enabled: site.enabled !== false,
    })
    setFormError('')
    setModalOpen(true)
  }

  async function saveSite() {
    setFormError('')
    const name = form.name.trim()
    const url = form.url.trim()
    if (!name || !url) {
      setFormError('名称与 URL 必填')
      return
    }
    await saveSub.run(async () => {
      try {
        await sendJSON(editing ? 'PUT' : 'POST', `${API}/sites`, {
          id: editing ? editing.id : 0,
          name,
          url,
          region: form.region,
          icon: form.icon.trim(),
          sort: Number.parseInt(form.sort, 10) || 0,
          enabled: form.enabled,
          category,
        })
        setModalOpen(false)
        setEditing(null)
        toast(`已保存站点：${name}`, { type: 'ok' })
        await remote.reload()
      } catch (error) {
        const msg = describeError(error)
        if (msg) setFormError(msg)
      }
    })
  }

  async function toggleEnabled(site: LinkedSiteItem) {
    const next = site.enabled === false
    try {
      await sendJSON('PUT', `${API}/sites`, {
        ...site,
        category,
        enabled: next,
      })
      toast(`已${next ? '上线' : '下线'}站点：${site.name}`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`切换状态失败：${msg}`, { type: 'err' })
    }
  }

  async function deleteSite(site: LinkedSiteItem) {
    const ok = await confirm({
      title: '删除站点',
      message: `确认删除站点「${site.name}」？该操作不可恢复。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    try {
      await sendJSON('DELETE', `${API}/sites?id=${encodeURIComponent(site.id)}`)
      toast(`已删除站点：${site.name}`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    }
  }

  function openSiteLogin(site: LinkedSiteItem) {
    const returnTo = '/f/datasource/linked'
    window.location.assign(`/f/datasource/login?id=${encodeURIComponent(site.id)}&return=${encodeURIComponent(returnTo)}`)
  }

  async function clearSiteSession(site: LinkedSiteItem) {
    const ok = await confirm({
      title: '清除代登录会话',
      message: `确认清除「${site.name}」在 OPS Site 中保存的会话 Cookie 与本地登录令牌？`,
      confirmText: '清除',
      danger: true,
    })
    if (!ok) return
    try {
      await sendJSON('POST', `/f/datasource/proxy/${encodeURIComponent(site.id)}/__ops/auth-clear`)
      clearLocalStorageSession(site.id)
      toast(`已清除：${site.name}`, { type: 'ok' })
      await loadAuthStates(rows)
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`清除会话失败：${msg}`, { type: 'err' })
    }
  }

  const columns: Column<LinkedSiteItem>[] = [
    { key: 'sort', title: '排序', width: '64px' },
    { key: 'icon', title: '图标', width: '64px', render: (row) => <span className="text-base">{row.icon || '🔗'}</span> },
    { key: 'name', title: '名称', mobile: 'primary', render: (row) => <span className="font-medium text-ink">{row.name}</span> },
    { key: 'region', title: '区域', mobile: 'secondary', render: (row) => row.region || '—' },
    {
      key: 'enabled',
      title: '状态',
      mobile: 'secondary',
      render: (row) => {
        const up = row.enabled !== false
        return (
          <Btn
            size="sm"
            variant={up ? 'default' : 'danger'}
            disabled={!canWrite}
            title={!canWrite ? READONLY_TITLE : undefined}
            onClick={() => void toggleEnabled(row)}
          >
            {up ? '🟢 上线' : '⚪ 下线'}
          </Btn>
        )
      },
    },
    {
      key: 'url',
      title: 'URL',
      wrap: true,
      render: (row) => (
        <a
          href={row.url}
          target="_blank"
          rel="noopener noreferrer"
          className="font-mono text-xs text-accent hover:underline break-all"
        >
          {row.url}
        </a>
      ),
    },
  ]

  if (!isOps) {
    columns.push({
      key: 'auth',
      title: '代登录',
      mobile: 'secondary',
      render: (row) => {
        const state = authStates[row.id]
        const canLoginSite = canWrite && levelOf(`linked-site:${row.id}`) === 'write'
        const loginDisabledTitle = !canWrite ? READONLY_TITLE : !canLoginSite ? '需同时在角色中授权该关联站点访问权限' : undefined
        if (!state) return <Badge tone="neutral">检查中…</Badge>
        if (state.error) {
          return (
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge tone="warn">状态未知</Badge>
              <Btn size="sm" disabled={!canLoginSite} title={loginDisabledTitle} onClick={() => openSiteLogin(row)}>
                登录
              </Btn>
            </div>
          )
        }
        if (!state.proxyable) {
          return (
            <div className="flex flex-wrap items-center gap-1.5">
              <span title="直连站点的 Cookie 由目标系统管理">
                <Badge tone="info">直连站点</Badge>
              </span>
              <Btn size="sm" disabled={!canLoginSite} title={loginDisabledTitle} onClick={() => openSiteLogin(row)}>
                打开登录
              </Btn>
            </div>
          )
        }
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            {state.has_session ? <Badge tone="good">🟢 已保存会话</Badge> : <Badge tone="neutral">⚪ 未登录</Badge>}
            <Btn size="sm" disabled={!canLoginSite} title={loginDisabledTitle} onClick={() => openSiteLogin(row)}>
              {state.has_session ? '重新登录' : '手动登录'}
            </Btn>
            {state.has_session && (
              <Btn
                size="sm"
                variant="danger"
                disabled={!canWrite}
                title={!canWrite ? READONLY_TITLE : undefined}
                onClick={() => void clearSiteSession(row)}
              >
                清除
              </Btn>
            )}
          </div>
        )
      },
    })
  }

  return (
    <div className="space-y-4">
      <div className="text-xs text-muted">{subtitle}</div>

      <ErrorBanner message={remote.error} onRetry={() => void remote.reload()} />

      <DataTable
        title={title}
        rows={rows}
        columns={columns}
        rowKey={(row) => String(row.id)}
        loading={remote.loading}
        empty="暂无站点，点击右上角新增"
        extra={
          <div className="flex flex-wrap items-center gap-2">
            <Btn size="sm" icon="refresh" onClick={() => void remote.reload()} disabled={remote.refreshing}>
              刷新
            </Btn>
            <Btn
              size="sm"
              variant="primary"
              icon="plus"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={openAdd}
            >
              新增站点
            </Btn>
          </div>
        }
        actions={(row) => (
          <>
            <Btn size="sm" disabled={!canWrite} title={!canWrite ? READONLY_TITLE : undefined} onClick={() => openEdit(row)}>
              编辑
            </Btn>
            <Btn
              size="sm"
              variant="danger"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void deleteSite(row)}
            >
              删除
            </Btn>
          </>
        )}
      />

      {modalOpen && (
        <Modal
          title={editing ? `编辑站点：${editing.name}` : '新增站点'}
          onClose={() => setModalOpen(false)}
          mode="form"
          size="sm"
          footer={
            <>
              <Btn onClick={() => setModalOpen(false)}>取消</Btn>
              <Btn variant="primary" disabled={!canWrite || saveSub.busy} onClick={() => void saveSite()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />
            <Input label="名称 *" value={form.name} onChange={(v) => setForm((f) => ({ ...f, name: v }))} />
            <Input
              label="URL *"
              value={form.url}
              placeholder="https://..."
              onChange={(v) => setForm((f) => ({ ...f, url: v }))}
            />
            <Select
              label="区域（所属地域）"
              value={form.region}
              options={REGION_OPTIONS}
              onChange={(v) => setForm((f) => ({ ...f, region: v }))}
            />
            <Input
              label="图标（可空，保存时自动生成）"
              value={form.icon}
              onChange={(v) => setForm((f) => ({ ...f, icon: v }))}
            />
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="flex flex-col justify-end">
                <Switch
                  checked={form.enabled}
                  label={form.enabled ? '上线' : '下线'}
                  onChange={(v) => setForm((f) => ({ ...f, enabled: v }))}
                />
              </div>
              <Input
                label="排序"
                type="number"
                value={form.sort}
                onChange={(v) => setForm((f) => ({ ...f, sort: v }))}
              />
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}
