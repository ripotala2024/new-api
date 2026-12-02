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

const PERM_OPTIONS: ReadonlyArray<readonly [PermLevel, string]> = [
  ['none', '无权限'],
  ['read', '只读'],
  ['write', '读写'],
]

function buildPermMap(features: AdminFeature[], existing: RolePerm[] | null): Record<string, PermLevel> {
  const byFeature: Record<string, PermLevel> = {}
  for (const f of features) byFeature[f.id] = 'none'
  for (const p of existing ?? []) {
    if (p.level === 'read' || p.level === 'write') {
      byFeature[p.feature_id] = p.level
    }
  }
  return byFeature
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

  const featureTitleById = useMemo(() => {
    const map = new Map<string, string>()
    for (const f of features) map.set(f.id, f.title)
    return map
  }, [features])

  const totalAssignedUsers = useMemo(() => roles.reduce((sum, r) => sum + r.user_count, 0), [roles])

  function openCreate() {
    setEditingRole(null)
    setRoleName('')
    setPermMap(buildPermMap(features, null))
    setFormError('')
    setModalOpen(true)
  }

  function openEdit(role: AdminRole) {
    setEditingRole(role)
    setRoleName(role.name)
    setPermMap(buildPermMap(features, role.perms))
    setFormError('')
    setModalOpen(true)
  }

  function setAllPerms(level: PermLevel) {
    const next: Record<string, PermLevel> = {}
    for (const f of features) next[f.id] = level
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
        const list = row.perms ?? []
        const writeItems = list.filter((p) => p.level === 'write')
        const readItems = list.filter((p) => p.level === 'read')
        if (writeItems.length === 0 && readItems.length === 0) {
          return <span className="text-xs text-muted">无权限</span>
        }
        const summaryTitle = list
          .map((p) => `${featureTitleById.get(p.feature_id) ?? p.feature_id}（${p.level === 'write' ? '读写' : '只读'}）`)
          .join('、')
        return (
          <div className="flex flex-wrap items-center gap-1.5" title={summaryTitle}>
            {writeItems.length > 0 && <Badge tone="good">读写 {writeItems.length} 项</Badge>}
            {readItems.length > 0 && <Badge tone="info">只读 {readItems.length} 项</Badge>}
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

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-3">
        <Metric label="角色总数" value={roles.length} />
        <Metric label="已分配用户" value={totalAssignedUsers} />
        <Metric label="可授权功能项" value={features.length} />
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
          size="md"
          footer={
            <>
              <Btn onClick={() => setModalOpen(false)}>取消</Btn>
              <Btn variant="primary" disabled={saveSub.busy} onClick={() => void saveRole()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />

            <Input
              label="角色名 *"
              value={roleName}
              placeholder="例如：运维、只读观察员"
              onChange={setRoleName}
            />

            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-medium text-muted">功能权限矩阵（{features.length} 项）</span>
                <div className="flex flex-wrap gap-1.5">
                  <Btn size="sm" onClick={() => setAllPerms('none')}>
                    全部无权限
                  </Btn>
                  <Btn size="sm" onClick={() => setAllPerms('read')}>
                    全部只读
                  </Btn>
                  <Btn size="sm" onClick={() => setAllPerms('write')}>
                    全部读写
                  </Btn>
                </div>
              </div>

              {features.length === 0 ? (
                <div className="rounded-lg border border-dashed border-line p-6 text-center text-xs text-muted">
                  暂无可配置的功能项
                </div>
              ) : (
                <div className="divide-y divide-line overflow-hidden rounded-lg border border-line">
                  {features.map((f) => {
                    const current = permMap[f.id] ?? 'none'
                    return (
                      <div
                        key={f.id}
                        className="flex flex-col gap-2 px-3.5 py-2.5 transition hover:bg-slate-50/70 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5 text-sm font-medium text-ink">
                            <span>{f.title}</span>
                            {f.id === 'datasource' && (
                              <span className="text-xs font-normal text-muted">（含「渠道余额监控」菜单）</span>
                            )}
                          </div>
                          <div className="font-mono text-[11px] text-muted">{f.id}</div>
                        </div>

                        <div role="radiogroup" aria-label={`${f.title} 权限`} className="flex shrink-0 items-center gap-1.5">
                          {PERM_OPTIONS.map(([level, label]) => {
                            const checked = current === level
                            return (
                              <label
                                key={level}
                                className={cx(
                                  'inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-medium transition select-none',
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
              )}
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}
