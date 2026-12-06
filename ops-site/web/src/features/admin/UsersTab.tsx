import { useMemo, useState } from 'react'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, Metric, Segmented, Select, type SelectOption } from '../../components/ui'
import { describeError, getJSON, sendJSON } from '../../lib/api'
import { formatDateTime } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import { partitionAdminUsers, type UserStatusFilter } from './user-status'
import { ADMIN_API, type AdminRole, type AdminUser, type RolesResponse, type UsersResponse } from './types'

type UserForm = {
  username: string
  realName: string
  password: string
  roleId: string
}

function formatUserLabel(user: Pick<AdminUser, 'Username' | 'RealName'>): string {
  const real = user.RealName?.trim()
  return real ? `${real}（${user.Username}）` : user.Username
}

export function UsersTab() {
  const { toast, confirm } = useFeedback()
  const [busyUserId, setBusyUserId] = useState<number | null>(null)
  const [statusFilter, setStatusFilter] = useState<UserStatusFilter>('enabled')

  // 新建 / 编辑用户弹窗状态
  const [userModalOpen, setUserModalOpen] = useState(false)
  const [editingUser, setEditingUser] = useState<AdminUser | null>(null)
  const [form, setForm] = useState<UserForm>({ username: '', realName: '', password: '', roleId: '' })
  const [formError, setFormError] = useState('')
  const saveSub = useSubmitting()

  // 重置密码弹窗状态
  const [pwTarget, setPwTarget] = useState<AdminUser | null>(null)
  const [newPassword, setNewPassword] = useState('')
  const [pwError, setPwError] = useState('')
  const pwSub = useSubmitting()

  const remote = useRemote('admin-users', async (signal) => {
    const [usersResp, rolesResp] = await Promise.all([
      getJSON<UsersResponse>(`${ADMIN_API}/users`, { signal }),
      getJSON<RolesResponse>(`${ADMIN_API}/roles`, { signal }),
    ])
    return {
      users: usersResp.users ?? [],
      roles: rolesResp.roles ?? [],
    }
  })

  const users = remote.data?.users ?? []
  const roles: AdminRole[] = remote.data?.roles ?? []

  const usersByStatus = useMemo(() => partitionAdminUsers(users), [users])
  const enabledCount = usersByStatus.enabled.length
  const disabledCount = usersByStatus.disabled.length

  const roleOptions = useMemo<SelectOption[]>(() => {
    if (roles.length === 0) return [['', '暂无角色，请先在「角色管理」中新建']]
    const list: SelectOption[] = roles.map((r) => [String(r.id), r.name])
    if (editingUser && editingUser.RoleID > 0 && !roles.some((r) => r.id === editingUser.RoleID)) {
      list.unshift([String(editingUser.RoleID), editingUser.RoleName || `角色 #${editingUser.RoleID}`])
    }
    return list
  }, [roles, editingUser])

  function openCreate() {
    setEditingUser(null)
    setForm({
      username: '',
      realName: '',
      password: '',
      roleId: roles[0] ? String(roles[0].id) : '',
    })
    setFormError('')
    setUserModalOpen(true)
  }

  function openEdit(user: AdminUser) {
    setEditingUser(user)
    setForm({
      username: user.Username,
      realName: user.RealName || '',
      password: '',
      roleId: user.RoleID > 0 ? String(user.RoleID) : roles[0] ? String(roles[0].id) : '',
    })
    setFormError('')
    setUserModalOpen(true)
  }

  function openResetPw(user: AdminUser) {
    setPwTarget(user)
    setNewPassword('')
    setPwError('')
  }

  async function saveUser() {
    setFormError('')
    const username = form.username.trim()
    const realName = form.realName.trim()
    const password = form.password
    const roleId = Number.parseInt(form.roleId, 10)

    if (!editingUser && !username) {
      setFormError('请填写用户名')
      return
    }
    if (!editingUser && password.length < 6) {
      setFormError('密码长度不能少于 6 位')
      return
    }
    if (editingUser && password && password.length < 6) {
      setFormError('新密码长度不能少于 6 位')
      return
    }
    if (!Number.isFinite(roleId) || roleId <= 0) {
      setFormError('请选择角色')
      return
    }

    await saveSub.run(async () => {
      let partiallyUpdated = false
      try {
        if (editingUser) {
          if (realName !== (editingUser.RealName || '').trim()) {
            await sendJSON('POST', `${ADMIN_API}/users/real-name`, { id: editingUser.ID, real_name: realName })
            partiallyUpdated = true
          }
          if (roleId !== editingUser.RoleID) {
            await sendJSON('POST', `${ADMIN_API}/users/role`, { id: editingUser.ID, role_id: roleId })
            partiallyUpdated = true
          }
          if (password) {
            await sendJSON('POST', `${ADMIN_API}/users/password`, { id: editingUser.ID, password })
          }
        } else {
          await sendJSON('POST', `${ADMIN_API}/users`, { username, real_name: realName, password, role_id: roleId })
        }
        setUserModalOpen(false)
        setEditingUser(null)
        toast('保存成功', { type: 'ok' })
        await remote.reload()
      } catch (error) {
        const msg = describeError(error)
        if (msg) setFormError(msg)
        if (partiallyUpdated) void remote.reload()
      }
    })
  }

  async function submitResetPw() {
    if (!pwTarget) return
    setPwError('')
    if (!newPassword) {
      setPwError('请填写新密码')
      return
    }
    if (newPassword.length < 6) {
      setPwError('新密码长度不能少于 6 位')
      return
    }
    const target = pwTarget
    await pwSub.run(async () => {
      try {
        await sendJSON('POST', `${ADMIN_API}/users/password`, { id: target.ID, password: newPassword })
        setPwTarget(null)
        setNewPassword('')
        toast('密码已重置', { type: 'ok' })
      } catch (error) {
        const msg = describeError(error)
        if (msg) setPwError(msg)
      }
    })
  }

  async function toggleStatus(user: AdminUser) {
    if (busyUserId !== null) return
    const nextStatus = user.Status === 1 ? 0 : 1
    const label = nextStatus === 1 ? '启用' : '禁用'
    const ok = await confirm({
      title: `${label}用户`,
      message: `确定要${label}用户「${formatUserLabel(user)}」吗？${nextStatus === 0 ? '禁用后该用户将无法继续访问系统。' : ''}`,
      confirmText: label,
      danger: nextStatus === 0,
    })
    if (!ok) return
    setBusyUserId(user.ID)
    try {
      await sendJSON('POST', `${ADMIN_API}/users/status`, { id: user.ID, status: nextStatus })
      // 写入已成功：即使随后刷新失败，也不要让账号留在原状态列表中。
      remote.setData((current) => current && ({
        ...current,
        users: current.users.map((row) => row.ID === user.ID ? { ...row, Status: nextStatus } : row),
      }))
      toast(`${label}成功`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`${label}失败：${msg}`, { type: 'err' })
    } finally {
      setBusyUserId(null)
    }
  }

  async function deleteUser(user: AdminUser) {
    if (busyUserId !== null) return
    const ok = await confirm({
      title: '删除用户',
      message: `确定删除用户「${formatUserLabel(user)}」？此操作不可恢复。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    setBusyUserId(user.ID)
    try {
      await sendJSON('POST', `${ADMIN_API}/users/delete`, { id: user.ID })
      toast('已删除', { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    } finally {
      setBusyUserId(null)
    }
  }

  const columns: Column<AdminUser>[] = [
    { key: 'ID', title: 'ID', width: '72px' },
    {
      key: 'RealName',
      title: '真实姓名',
      mobile: 'primary',
      render: (row) =>
        row.RealName?.trim() ? (
          <span className="font-medium text-ink">{row.RealName}</span>
        ) : (
          <span className="text-xs text-muted">未填写</span>
        ),
    },
    {
      key: 'Username',
      title: '用户名',
      mobile: 'secondary',
      render: (row) => <span className="font-mono text-xs text-slate-700">{row.Username}</span>,
    },
    {
      key: 'RoleName',
      title: '角色',
      mobile: 'secondary',
      render: (row) => (row.RoleName ? <Badge tone="info">{row.RoleName}</Badge> : <span className="text-muted">—</span>),
    },
    {
      key: 'Status',
      title: '状态',
      mobile: 'secondary',
      render: (row) => (row.Status === 1 ? <Badge tone="good">启用</Badge> : <Badge tone="neutral">禁用</Badge>),
    },
    {
      key: 'CreatedAt',
      title: '创建时间',
      render: (row) => formatDateTime(row.CreatedAt),
    },
  ]

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Metric label="运维账号数" value={users.length} />
        <Metric label="已启用" value={enabledCount} tone={enabledCount > 0 ? 'good' : undefined} />
        <Metric label="已禁用" value={disabledCount} tone={disabledCount > 0 ? 'warn' : undefined} />
        <Metric label="可用角色" value={roles.length} />
      </div>

      <ErrorBanner message={remote.error} onRetry={() => void remote.reload()} />

      <DataTable
        title="用户列表"
        rows={usersByStatus[statusFilter]}
        columns={columns}
        rowKey={(row) => String(row.ID)}
        loading={remote.loading}
        empty={statusFilter === 'enabled' ? '暂无启用用户' : '暂无禁用用户'}
        extra={
          <div className="flex flex-wrap items-center gap-2">
            <Segmented<UserStatusFilter>
              ariaLabel="用户状态筛选"
              value={statusFilter}
              options={[
                ['enabled', `已启用 (${enabledCount})`],
                ['disabled', `已禁用 (${disabledCount})`],
              ]}
              onChange={setStatusFilter}
            />
            <Btn size="sm" icon="refresh" onClick={() => void remote.reload()} disabled={remote.refreshing}>
              刷新
            </Btn>
            <Btn size="sm" variant="primary" icon="plus" disabled={remote.loading} onClick={openCreate}>
              新建用户
            </Btn>
          </div>
        }
        actions={(row) => {
          const busy = busyUserId === row.ID
          return (
            <>
              <Btn size="sm" disabled={busy} onClick={() => openEdit(row)}>
                编辑
              </Btn>
              <Btn size="sm" disabled={busy} onClick={() => openResetPw(row)}>
                改密码
              </Btn>
              <Btn size="sm" disabled={busy} onClick={() => void toggleStatus(row)}>
                {row.Status === 1 ? '禁用' : '启用'}
              </Btn>
              <Btn size="sm" variant="danger" disabled={busy} onClick={() => void deleteUser(row)}>
                删除
              </Btn>
            </>
          )
        }}
      />

      {userModalOpen && (
        <Modal
          title={editingUser ? `编辑用户：${formatUserLabel(editingUser)}` : '新建用户'}
          onClose={() => setUserModalOpen(false)}
          mode="form"
          size="sm"
          footer={
            <>
              <Btn onClick={() => setUserModalOpen(false)}>取消</Btn>
              <Btn variant="primary" disabled={saveSub.busy} onClick={() => void saveUser()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />
            <Input
              label="用户名 *"
              value={form.username}
              disabled={Boolean(editingUser)}
              placeholder="输入运维登录用户名（不可与超管同名）"
              onChange={(v) => setForm((f) => ({ ...f, username: v }))}
            />
            <Input
              label="真实姓名"
              value={form.realName}
              placeholder="输入员工真实姓名（如：张三）"
              hint="用于在用户列表、审计日志及侧栏中标识员工真实身份"
              onChange={(v) => setForm((f) => ({ ...f, realName: v }))}
            />
            <Input
              label={editingUser ? '新密码（可选，≥6位）' : '密码（≥6位） *'}
              type="password"
              value={form.password}
              placeholder={editingUser ? '留空则不修改密码' : '至少 6 位字符'}
              hint={editingUser ? '留空表示仅更新姓名或角色，不改动当前密码' : undefined}
              onChange={(v) => setForm((f) => ({ ...f, password: v }))}
            />
            <Select
              label="角色 *"
              value={form.roleId}
              options={roleOptions}
              disabled={roles.length === 0}
              onChange={(v) => setForm((f) => ({ ...f, roleId: v }))}
            />
          </div>
        </Modal>
      )}

      {pwTarget && (
        <Modal
          title={`重置密码：${formatUserLabel(pwTarget)}`}
          onClose={() => setPwTarget(null)}
          mode="form"
          size="sm"
          footer={
            <>
              <Btn onClick={() => setPwTarget(null)}>取消</Btn>
              <Btn variant="primary" disabled={pwSub.busy} onClick={() => void submitResetPw()}>
                {pwSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={pwError} onClose={() => setPwError('')} />
            <Input
              label="新密码（≥6位） *"
              type="password"
              value={newPassword}
              placeholder="请输入至少 6 位新密码"
              onChange={setNewPassword}
              onEnter={() => void submitResetPw()}
            />
          </div>
        </Modal>
      )}
    </div>
  )
}
