import { useMemo, useState } from 'react'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, Metric, cx } from '../../components/ui'
import { ApiError, SessionExpiredError, describeError, getJSON, redirectToLogin, sendJSON } from '../../lib/api'
import { formatDateTime } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import {
  ADMIN_API,
  type AdminFeature,
  type AdminRole,
  type FeaturesResponse,
  type PermLevel,
  type RolePerm,
  type RolesResponse,
} from './types'

const DEFAULT_LEVELS: readonly PermLevel[] = ['none', 'read', 'write']
const DEFAULT_LABELS: Record<PermLevel, string> = {
  none: '无权限',
  read: '只读',
  write: '读写',
}

const LEGACY_DATASOURCE_SUB_IDS = new Set([
  'datasource-monitor',
  'datasource-operate',
  'datasource-upstream',
  'datasource-linked',
  'datasource-ops',
  'datasource-monitor-sites',
])

const LEGACY_PROBE_IDS = new Set(['probe-intelligence', 'probe-availability'])

type FeatureGroup = {
  name: string
  order: number
  kind: 'feature' | 'linked-site' | 'ops-site'
  items: AdminFeature[]
}

function allowedLevelsOf(feature: AdminFeature): readonly PermLevel[] {
  return feature.levels && feature.levels.length > 0 ? feature.levels : DEFAULT_LEVELS
}

function levelLabelOf(feature: AdminFeature, level: PermLevel): string {
  return feature.level_labels?.[level] || DEFAULT_LABELS[level]
}

// clampLevel 将目标档位钳制到该权限项实际支持的档位，避免对只读项或站点项写入非法级别。
function clampLevel(feature: AdminFeature, target: PermLevel): PermLevel {
  const levels = allowedLevelsOf(feature)
  if (levels.includes(target)) return target
  if (target === 'write' && levels.includes('read')) return 'read'
  return 'none'
}

function buildPermMap(features: AdminFeature[], existing: RolePerm[] | null): {
  map: Record<string, PermLevel>
  expandedLegacy: boolean
} {
  const explicit: Record<string, PermLevel> = {}
  let legacyDatasource: PermLevel | '' = ''
  for (const p of existing ?? []) {
    if (p.level !== 'read' && p.level !== 'write') continue
    if (p.feature_id === 'datasource') {
      legacyDatasource = p.level
      continue
    }
    explicit[p.feature_id] = p.level
  }

  const map: Record<string, PermLevel> = {}
  let expandedLegacy = false
  for (const f of features) {
    const direct = explicit[f.id]
    if (direct) {
      map[f.id] = clampLevel(f, direct)
      continue
    }
    if (legacyDatasource) {
      if (LEGACY_DATASOURCE_SUB_IDS.has(f.id)) {
        map[f.id] = clampLevel(f, legacyDatasource)
        expandedLegacy = true
        continue
      }
      if (LEGACY_PROBE_IDS.has(f.id) || f.id.startsWith('ops-site:')) {
        map[f.id] = clampLevel(f, 'read')
        expandedLegacy = true
        continue
      }
      if (f.id.startsWith('linked-site:') && legacyDatasource === 'write') {
        map[f.id] = clampLevel(f, 'write')
        expandedLegacy = true
        continue
      }
    }
    map[f.id] = 'none'
  }
  return { map, expandedLegacy }
}

function groupFeatures(features: AdminFeature[]): FeatureGroup[] {
  const groups = new Map<string, FeatureGroup>()
  for (const f of features) {
    const name = f.group || '功能权限'
    const order = f.group_order ?? 99
    const kind: FeatureGroup['kind'] =
      f.kind === 'linked-site' ? 'linked-site' : f.kind === 'ops-site' ? 'ops-site' : 'feature'
    const existing = groups.get(name)
    if (existing) {
      existing.items.push(f)
      existing.order = Math.min(existing.order, order)
    } else {
      groups.set(name, { name, order, kind, items: [f] })
    }
  }
  return [...groups.values()].sort((a, b) => a.order - b.order)
}

function isLoginRedirect(response: Response): boolean {
  if (!response.redirected) return false
  try {
    return new URL(response.url).pathname === '/login'
  } catch {
    return false
  }
}

// 后端 POST /admin/api/roles/delete 在角色有关联用户时返回 409 {"in_use": N}，
// 通用 sendJSON 会丢弃非 error/message 字段，这里单独解析以准确展示占用人数。
async function deleteRoleRequest(id: number): Promise<{ ok: true } | { ok: false; inUse: number | null }> {
  const response = await fetch(`${ADMIN_API}/roles/delete`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ id }),
  })
  if (response.status === 401 || isLoginRedirect(response)) {
    redirectToLogin()
    throw new SessionExpiredError()
  }
  if (response.status === 409) {
    const text = await response.text().catch(() => '')
    try {
      const parsed = JSON.parse(text) as { in_use?: unknown }
      return { ok: false, inUse: typeof parsed.in_use === 'number' ? parsed.in_use : null }
    } catch {
      return { ok: false, inUse: null }
    }
  }
  if (!response.ok) {
    const text = (await response.text().catch(() => '')).trim()
    if (response.status === 403 && (!text || text.toLowerCase() === 'forbidden')) {
      throw new ApiError(403, '当前账号没有执行该操作的权限（403）')
    }
    throw new ApiError(response.status, text || `请求失败（HTTP ${response.status}）`)
  }
  return { ok: true }
}

export function RolesTab() {
  const { toast, confirm, alert } = useFeedback()
  const [busyRoleId, setBusyRoleId] = useState<number | null>(null)

  const [modalOpen, setModalOpen] = useState(false)
  const [editingRole, setEditingRole] = useState<AdminRole | null>(null)
  const [roleName, setRoleName] = useState('')
  const [permMap, setPermMap] = useState<Record<string, PermLevel>>({})
  const [expandedLegacy, setExpandedLegacy] = useState(false)
  const [formError, setFormError] = useState('')
  const saveSub = useSubmitting()

  const remote = useRemote('admin-roles', async (signal) => {
    const [rolesResp, featuresResp] = await Promise.all([
      getJSON<RolesResponse>(`${ADMIN_API}/roles`, { signal }),
      getJSON<FeaturesResponse>(`${ADMIN_API}/features`, { signal }),
    ])
    return {
      roles: rolesResp.roles ?? [],
      features: featuresResp.features ?? [],
    }
  })

  const roles = remote.data?.roles ?? []
  const features = remote.data?.features ?? []
  const featureGroups = useMemo(() => groupFeatures(features), [features])

  const featureById = useMemo(() => {
    const map = new Map<string, AdminFeature>()
    for (const f of features) map.set(f.id, f)
    return map
  }, [features])

  const counts = useMemo(() => {
    let menuCount = 0
    let siteCount = 0
    for (const f of features) {
      if (f.kind === 'linked-site' || f.kind === 'ops-site') siteCount++
      else menuCount++
    }
    return { menuCount, siteCount }
  }, [features])

  const totalAssignedUsers = useMemo(() => roles.reduce((sum, r) => sum + r.user_count, 0), [roles])

  function openCreate() {
    setEditingRole(null)
    setRoleName('')
    const built = buildPermMap(features, null)
    setPermMap(built.map)
    setExpandedLegacy(false)
    setFormError('')
    setModalOpen(true)
  }

  function openEdit(role: AdminRole) {
    setEditingRole(role)
    setRoleName(role.name)
    const built = buildPermMap(features, role.perms)
    setPermMap(built.map)
    setExpandedLegacy(built.expandedLegacy)
    setFormError('')
    setModalOpen(true)
  }

  function setGroupPerms(items: AdminFeature[], level: PermLevel) {
    setPermMap((prev) => {
      const next = { ...prev }
      for (const f of items) {
        next[f.id] = clampLevel(f, level)
      }
      return next
    })
  }

  function setAllPerms(mode: 'none' | 'feature-read' | 'max') {
    const next: Record<string, PermLevel> = {}
    for (const f of features) {
      if (mode === 'none') {
        next[f.id] = 'none'
      } else if (mode === 'feature-read') {
        next[f.id] = f.kind === 'linked-site' ? 'none' : clampLevel(f, 'read')
      } else {
        next[f.id] = clampLevel(f, 'write')
      }
    }
    setPermMap(next)
  }

  async function saveRole() {
    setFormError('')
    const name = roleName.trim()
    if (!name) {
      setFormError('请填写角色名')
      return
    }
    const perms: Array<{ feature_id: string; level: 'read' | 'write' }> = []
    for (const f of features) {
      const level = permMap[f.id] ?? 'none'
      if (level === 'read' || level === 'write') {
        perms.push({ feature_id: f.id, level })
      }
    }

    await saveSub.run(async () => {
      try {
        if (editingRole) {
          await sendJSON('POST', `${ADMIN_API}/roles/update`, { id: editingRole.id, name, perms })
        } else {
          await sendJSON('POST', `${ADMIN_API}/roles`, { name, perms })
        }
        setModalOpen(false)
        setEditingRole(null)
        toast('保存成功', { type: 'ok' })
        await remote.reload()
      } catch (error) {
        const msg = describeError(error)
        if (msg) setFormError(msg)
      }
    })
  }

  async function deleteRole(role: AdminRole) {
    if (busyRoleId !== null) return
    if (role.user_count > 0) {
      await alert({
        title: '无法删除角色',
        message: `角色「${role.name}」有 ${role.user_count} 个关联用户，请先移走他们再删除。`,
      })
      return
    }
    const ok = await confirm({
      title: '删除角色',
      message: `确定删除角色「${role.name}」？此操作不可恢复。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return

    setBusyRoleId(role.id)
    try {
      const res = await deleteRoleRequest(role.id)
      if (!res.ok) {
        await alert({
          title: '无法删除角色',
          message: `请先移走 ${res.inUse ?? '?'} 个用户再删除此角色。`,
        })
        await remote.reload()
        return
      }
      toast('已删除', { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    } finally {
      setBusyRoleId(null)
    }
  }

  const columns: Column<AdminRole>[] = [
    { key: 'id', title: 'ID', width: '72px' },
    {
      key: 'name',
      title: '角色名',
      mobile: 'primary',
      render: (row) => <span className="font-medium text-ink">{row.name}</span>,
    },
    {
      key: 'user_count',
      title: '关联用户数',
      mobile: 'secondary',
      render: (row) => <Badge tone={row.user_count > 0 ? 'info' : 'neutral'}>{row.user_count} 人</Badge>,
    },
    {
      key: 'perms',
      title: '权限概览',
      wrap: true,
      render: (row) => {
        const list = (row.perms ?? []).filter((p) => p.level === 'read' || p.level === 'write')
        if (list.length === 0) {
          return <span className="text-xs text-muted">无权限</span>
        }
        let featureWrite = 0
        let featureRead = 0
        let linkedCount = 0
        let opsCount = 0
        let hasLegacyDS = false
        for (const p of list) {
          if (p.feature_id === 'datasource') {
            hasLegacyDS = true
            if (p.level === 'write') featureWrite++
            else featureRead++
          } else if (p.feature_id.startsWith('linked-site:')) {
            linkedCount++
          } else if (p.feature_id.startsWith('ops-site:')) {
            opsCount++
          } else if (p.level === 'write') {
            featureWrite++
          } else {
            featureRead++
          }
        }
        const summaryTitle = list
          .map((p) => {
            const meta = featureById.get(p.feature_id)
            const title = meta?.title ?? (p.feature_id === 'datasource' ? '数据源设置（旧版汇总）' : p.feature_id)
            const label = meta
              ? levelLabelOf(meta, p.level as PermLevel)
              : p.level === 'write'
                ? '读写'
                : '只读'
            return `${title}（${label}）`
          })
          .join('、')
        return (
          <div className="flex flex-wrap items-center gap-1.5" title={summaryTitle}>
            {featureWrite > 0 && <Badge tone="good">功能读写 {featureWrite}</Badge>}
            {featureRead > 0 && <Badge tone="info">功能只读 {featureRead}</Badge>}
            {linkedCount > 0 && <Badge tone="good">关联系统 {linkedCount} 站</Badge>}
            {opsCount > 0 && <Badge tone="info">运维系统 {opsCount} 站</Badge>}
            {hasLegacyDS && <Badge tone="warn">含旧版汇总权限</Badge>}
          </div>
        )
      },
    },
    {
      key: 'updated_at',
      title: '更新时间',
      render: (row) => formatDateTime(row.updated_at),
    },
  ]

  const selectedCount = useMemo(
    () => Object.values(permMap).filter((v) => v === 'read' || v === 'write').length,
    [permMap],
  )

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Metric label="角色总数" value={roles.length} />
        <Metric label="已分配用户" value={totalAssignedUsers} />
        <Metric label="菜单子功能项" value={counts.menuCount} />
        <Metric label="可授权外部站点" value={counts.siteCount} />
      </div>

      <ErrorBanner message={remote.error} onRetry={() => void remote.reload()} />

      <DataTable
        title="角色列表"
        rows={roles}
        columns={columns}
        rowKey={(row) => String(row.id)}
        loading={remote.loading}
        empty="暂无角色"
        extra={
          <div className="flex flex-wrap items-center gap-2">
            <Btn size="sm" icon="refresh" onClick={() => void remote.reload()} disabled={remote.refreshing}>
              刷新
            </Btn>
            <Btn size="sm" variant="primary" icon="plus" disabled={remote.loading} onClick={openCreate}>
              新建角色
            </Btn>
          </div>
        }
        actions={(row) => {
          const busy = busyRoleId === row.id
          return (
            <>
              <Btn size="sm" disabled={busy} onClick={() => openEdit(row)}>
                编辑
              </Btn>
              <Btn size="sm" variant="danger" disabled={busy} onClick={() => void deleteRole(row)}>
                删除
              </Btn>
            </>
          )
        }}
      />

      {modalOpen && (
        <Modal
          title={editingRole ? `编辑角色：${editingRole.name}` : '新建角色'}
          onClose={() => setModalOpen(false)}
          mode="form"
          size="lg"
          footer={
            <>
              <div className="mr-auto text-xs text-muted">
                已授予 <span className="font-semibold text-ink">{selectedCount}</span> / {features.length} 项权限
              </div>
              <Btn onClick={() => setModalOpen(false)}>取消</Btn>
              <Btn variant="primary" disabled={saveSub.busy} onClick={() => void saveRole()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-5">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />

            <Input
              label="角色名 *"
              value={roleName}
              placeholder="例如：日常运维、财务只读、灵妙客服"
              onChange={setRoleName}
            />

            {expandedLegacy && (
              <div className="rounded-lg border border-sky-200 bg-sky-50/70 px-3.5 py-2.5 text-xs leading-relaxed text-sky-900">
                该角色当前保存有旧版「数据源设置」汇总权限，已自动展开映射到对应子模块与站点；调整后点击「保存」将升级为细粒度权限。
              </div>
            )}

            <div className="space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="text-xs font-semibold text-ink">按现行菜单与站点精细授权</div>
                  <div className="mt-0.5 text-[11px] text-muted">
                    所有菜单子功能、数据源各分类、关联系统及运维系统均可按角色独立分配
                  </div>
                </div>
                <div className="flex flex-wrap gap-1.5">
                  <Btn size="sm" onClick={() => setAllPerms('none')}>
                    全部清空
                  </Btn>
                  <Btn size="sm" onClick={() => setAllPerms('feature-read')}>
                    业务全只读
                  </Btn>
                  <Btn size="sm" onClick={() => setAllPerms('max')}>
                    全部满权限
                  </Btn>
                </div>
              </div>

              {featureGroups.length === 0 ? (
                <div className="rounded-lg border border-dashed border-line p-6 text-center text-xs text-muted">
                  暂无可配置的功能项
                </div>
              ) : (
                <div className="space-y-4">
                  {featureGroups.map((group) => {
                    const isSiteGroup = group.kind === 'linked-site' || group.kind === 'ops-site'
                    const hasWriteInGroup = group.items.some((f) => allowedLevelsOf(f).includes('write'))
                    const hasReadInGroup = group.items.some((f) => allowedLevelsOf(f).includes('read'))
                    const activeInGroup = group.items.filter((f) => {
                      const lvl = permMap[f.id] ?? 'none'
                      return lvl === 'read' || lvl === 'write'
                    }).length

                    return (
                      <section key={group.name} className="overflow-hidden rounded-xl border border-line bg-white">
                        <header className="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-slate-50/80 px-3.5 py-2.5">
                          <div className="flex items-center gap-2">
                            <span className="text-xs font-semibold tracking-wide text-ink">{group.name}</span>
                            <Badge tone={activeInGroup > 0 ? 'info' : 'neutral'}>
                              {activeInGroup} / {group.items.length}
                            </Badge>
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            <Btn size="sm" onClick={() => setGroupPerms(group.items, 'none')}>
                              {isSiteGroup ? '全部取消' : '本组清空'}
                            </Btn>
                            {isSiteGroup ? (
                              <Btn
                                size="sm"
                                onClick={() =>
                                  setGroupPerms(group.items, group.kind === 'linked-site' ? 'write' : 'read')
                                }
                              >
                                全部允许
                              </Btn>
                            ) : (
                              <>
                                {hasReadInGroup && (
                                  <Btn size="sm" onClick={() => setGroupPerms(group.items, 'read')}>
                                    本组只读
                                  </Btn>
                                )}
                                {hasWriteInGroup && (
                                  <Btn size="sm" onClick={() => setGroupPerms(group.items, 'write')}>
                                    本组读写
                                  </Btn>
                                )}
                              </>
                            )}
                          </div>
                        </header>

                        <div
                          className={cx(
                            isSiteGroup
                              ? 'grid grid-cols-1 divide-y divide-line md:grid-cols-2 md:divide-y-0'
                              : 'divide-y divide-line',
                          )}
                        >
                          {group.items.map((f) => {
                            const levels = allowedLevelsOf(f)
                            const current = permMap[f.id] ?? 'none'
                            return (
                              <div
                                key={f.id}
                                className={cx(
                                  'flex flex-col gap-2 px-3.5 py-2.5 transition hover:bg-slate-50/70 sm:flex-row sm:items-center sm:justify-between',
                                  isSiteGroup && 'md:border-b md:border-line md:odd:border-r',
                                )}
                              >
                                <div className="min-w-0">
                                  <div className="flex flex-wrap items-center gap-1.5 text-sm font-medium text-ink">
                                    <span className="truncate">{f.title}</span>
                                    {f.enabled === false && <Badge tone="neutral">已下线</Badge>}
                                  </div>
                                  <div className="mt-0.5 text-[11px] text-muted">
                                    {f.description ? (
                                      <span>{f.description}</span>
                                    ) : (
                                      <span className="font-mono">{f.id}</span>
                                    )}
                                  </div>
                                </div>

                                <div
                                  role="radiogroup"
                                  aria-label={`${f.title} 权限`}
                                  className="flex shrink-0 items-center gap-1.5"
                                >
                                  {levels.map((level) => {
                                    const checked = current === level
                                    const label = levelLabelOf(f, level)
                                    return (
                                      <label
                                        key={level}
                                        className={cx(
                                          'inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-medium whitespace-nowrap transition select-none',
                                          checked
                                            ? level === 'write'
                                              ? 'border-emerald-300 bg-emerald-50 text-emerald-800'
                                              : level === 'read'
                                                ? 'border-sky-300 bg-sky-50 text-sky-800'
                                                : 'border-slate-300 bg-slate-100 text-ink'
                                            : 'border-line bg-white text-muted hover:bg-slate-50',
                                        )}
                                      >
                                        <input
                                          type="radio"
                                          name={`perm-${f.id}`}
                                          value={level}
                                          checked={checked}
                                          onChange={() => setPermMap((prev) => ({ ...prev, [f.id]: level }))}
                                          className="accent-teal-700"
                                        />
                                        {label}
                                      </label>
                                    )
                                  })}
                                </div>
                              </div>
                            )
                          })}
                        </div>
                      </section>
                    )
                  })}
                </div>
              )}
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}
