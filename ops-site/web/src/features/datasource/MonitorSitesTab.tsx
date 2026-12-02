import { useMemo, useState } from 'react'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, Switch } from '../../components/ui'
import { describeError, getJSON, sendJSON } from '../../lib/api'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import { READONLY_TITLE, type MonitorSiteItem } from './types'

const API = '/f/datasource/api/monitor-sites'
// 与后端 maxMonitorSiteNameLen 一致：名称用于移动端分段条标签，最多 6 个字。
const MAX_NAME = 6

type MonitorSiteForm = {
  id: number
  name: string
  url: string
  note: string
  sort: string
  enabled: boolean
}

function emptyForm(): MonitorSiteForm {
  return { id: 0, name: '', url: '', note: '', sort: '0', enabled: true }
}

export function MonitorSitesTab({ canWrite }: { canWrite: boolean }) {
  const { toast, confirm } = useFeedback()
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<MonitorSiteItem | null>(null)
  const [form, setForm] = useState<MonitorSiteForm>(emptyForm)
  const [formError, setFormError] = useState('')
  const saveSub = useSubmitting()

  const remote = useRemote('datasource-monitor-sites', (signal) =>
    getJSON<{ sites?: MonitorSiteItem[] }>(API, { signal }).then((res) => res.sites ?? []),
  )

  const rows = useMemo(
    () => [...(remote.data ?? [])].sort((a, b) => (a.sort || 0) - (b.sort || 0) || a.id - b.id),
    [remote.data],
  )

  const segNo = useMemo(() => {
    const map = new Map<number, number>()
    let seg = 0
    for (const row of rows) {
      if (row.enabled !== false) map.set(row.id, ++seg)
    }
    return map
  }, [rows])

  function openAdd() {
    setEditing(null)
    setForm(emptyForm())
    setFormError('')
    setModalOpen(true)
  }

  function openEdit(site: MonitorSiteItem) {
    setEditing(site)
    setForm({
      id: site.id,
      name: site.name,
      url: site.url,
      note: site.note || '',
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
      setFormError('名称与地址必填')
      return
    }
    if ([...name].length > MAX_NAME) {
      setFormError(`名称最多 ${MAX_NAME} 个字`)
      return
    }
    await saveSub.run(async () => {
      try {
        await sendJSON(editing ? 'PUT' : 'POST', API, {
          id: editing ? editing.id : 0,
          name,
          url,
          note: form.note.trim(),
          sort: Number.parseInt(form.sort, 10) || 0,
          enabled: form.enabled,
        })
        setModalOpen(false)
        setEditing(null)
        toast(`已保存监控站点：${name}`, { type: 'ok' })
        await remote.reload()
      } catch (error) {
        const msg = describeError(error)
        if (msg) setFormError(msg)
      }
    })
  }

  async function toggleEnabled(site: MonitorSiteItem) {
    const next = site.enabled === false
    try {
      await sendJSON('PUT', API, { ...site, enabled: next })
      toast(`已${next ? '上线' : '下线'}：${site.name}`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`切换状态失败：${msg}`, { type: 'err' })
    }
  }

  async function deleteSite(site: MonitorSiteItem) {
    const ok = await confirm({
      title: '删除监控站点',
      message: `确认删除「${site.name}」？检测站与移动端监控列表将不再出现该站点。该操作不可恢复。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    try {
      await sendJSON('DELETE', `${API}?id=${encodeURIComponent(site.id)}`)
      toast(`已删除：${site.name}`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    }
  }

  const columns: Column<MonitorSiteItem>[] = [
    {
      key: 'seg',
      title: '分段',
      mobile: 'secondary',
      render: (row) =>
        segNo.has(row.id) ? <Badge tone="info">第 {segNo.get(row.id)} 段</Badge> : <Badge tone="neutral">不出现</Badge>,
    },
    { key: 'sort', title: '排序', width: '64px' },
    {
      key: 'name',
      title: '名称（分段标签）',
      mobile: 'primary',
      render: (row) => <span className="font-medium text-ink">{row.name}</span>,
    },
    {
      key: 'url',
      title: '地址',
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
    { key: 'note', title: '备注', wrap: true, render: (row) => row.note || '—' },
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
  ]

  return (
    <div className="space-y-4">
      <div className="text-xs text-muted">
        智力监测 / 可用性监测与移动端「监控」tab 的目标站点由本表驱动：一条上线站点 = 一个分段，顺序按「排序」升序。仅存名称/地址/备注，无凭据
      </div>

      <ErrorBanner message={remote.error} onRetry={() => void remote.reload()} />

      <DataTable
        title="监控站点"
        rows={rows}
        columns={columns}
        rowKey={(row) => String(row.id)}
        loading={remote.loading}
        empty="暂无监控站点，点击右上角新增"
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
              新增监控站点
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
          title={editing ? `编辑监控站点：${editing.name}` : '新增监控站点'}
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
            <Input
              label="名称 *"
              value={form.name}
              placeholder="如：模型智力"
              hint={`会直接显示在分段条上，最多 ${MAX_NAME} 个字。例：模型智力、可用性、智力·内部`}
              onChange={(v) => setForm((f) => ({ ...f, name: v }))}
            />
            <Input
              label="地址 *"
              value={form.url}
              placeholder="https://... 或 http://10.x.x.x:端口/路径"
              hint="完整地址（含要打开的子路径）。http + 内网 IP 的站点会自动经服务端反代内嵌，避免混合内容拦截"
              onChange={(v) => setForm((f) => ({ ...f, url: v }))}
            />
            <Input
              label="备注（可空）"
              value={form.note}
              hint="只在本页显示，不进移动端界面"
              onChange={(v) => setForm((f) => ({ ...f, note: v }))}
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
                hint="升序，决定分段顺序"
                onChange={(v) => setForm((f) => ({ ...f, sort: v }))}
              />
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}
