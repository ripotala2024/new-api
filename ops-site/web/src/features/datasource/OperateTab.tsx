import { useMemo, useState } from 'react'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, Metric, Select, cx } from '../../components/ui'
import { ApiError, describeError, getJSON, sendJSON } from '../../lib/api'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import {
  READONLY_TITLE,
  type OperateStation,
  type OperateStationsResponse,
  type OperateTestResult,
  type SqlExecActionResp,
  type SqlExecState,
  type WhitelistEntry,
} from './types'

const API = '/f/datasource/api/operate'

type SkMode = 'keep' | 'change'
type AnalyticsSkMode = 'keep' | 'change' | 'clear'

type StationForm = {
  id: string
  name: string
  base_url: string
  uid: string
  sk: string
  skMode: SkMode
  is_default: boolean
  is_main: boolean
  latmon_enabled: boolean
  errmon_enabled: boolean
  analytics_url: string
  analytics_sk: string
  analyticsSkMode: AnalyticsSkMode
  sort: string
}

function emptyForm(): StationForm {
  return {
    id: '',
    name: '',
    base_url: '',
    uid: '',
    sk: '',
    skMode: 'change',
    is_default: false,
    is_main: false,
    latmon_enabled: true,
    errmon_enabled: true,
    analytics_url: '',
    analytics_sk: '',
    analyticsSkMode: 'change',
    sort: '0',
  }
}

function formFromStation(s: OperateStation): StationForm {
  return {
    id: s.id,
    name: s.name,
    base_url: s.base_url,
    uid: String(s.uid ?? ''),
    sk: '',
    skMode: 'keep',
    is_default: Boolean(s.is_default),
    is_main: Boolean(s.is_main),
    latmon_enabled: s.latmon_enabled !== false,
    errmon_enabled: s.errmon_enabled !== false,
    analytics_url: s.analytics_url || '',
    analytics_sk: '',
    analyticsSkMode: s.has_analytics_sk ? 'keep' : 'change',
    sort: String(s.sort ?? 0),
  }
}

// isValidIPOrCIDR 基础格式校验：IPv4/IPv6 单 IP 或带掩码 CIDR（与旧页保持一致）。
function isValidIPOrCIDR(raw: string) {
  const s = raw.trim()
  const match = s.match(/^([^/]+)(?:\/(\d{1,3}))?$/)
  if (!match) return false
  const host = match[1]
  const mask = match[2]
  const isV4 =
    /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.test(host) &&
    host.split('.').every((octet) => Number(octet) >= 0 && Number(octet) <= 255)
  const isV6 = /^[0-9a-fA-F:]+$/.test(host) && host.includes(':')
  if (!isV4 && !isV6) return false
  if (mask !== undefined) {
    const maxMask = isV4 ? 32 : 128
    const num = Number(mask)
    if (num < 0 || num > maxMask) return false
  }
  return true
}

export function OperateTab({ canWrite }: { canWrite: boolean }) {
  const { toast, confirm } = useFeedback()
  const [secretMissing, setSecretMissing] = useState(false)
  const [testResults, setTestResults] = useState<Record<string, OperateTestResult>>({})
  const [sqlExecResults, setSqlExecResults] = useState<Record<string, SqlExecState>>({})

  // 新增/编辑弹窗状态
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<OperateStation | null>(null)
  const [form, setForm] = useState<StationForm>(emptyForm)
  const [formError, setFormError] = useState('')
  const [modalTest, setModalTest] = useState<{ text: string; tone: 'muted' | 'good' | 'bad' } | null>(null)
  const saveSub = useSubmitting()
  const testSub = useSubmitting()

  // SQL 白名单弹窗状态
  const [wlStation, setWlStation] = useState<OperateStation | null>(null)
  const [wlEntries, setWlEntries] = useState<WhitelistEntry[]>([])
  const [wlRowModal, setWlRowModal] = useState<{ index: number; ip: string; note: string; error: string } | null>(null)
  const wlSaveSub = useSubmitting()

  const remote = useRemote('datasource-operate', async (signal) => {
    try {
      const resp = await getJSON<OperateStationsResponse>(`${API}/stations`, { signal })
      setSecretMissing(false)
      return resp.stations ?? []
    } catch (error) {
      if (error instanceof ApiError && error.status === 503) {
        setSecretMissing(true)
        throw new Error('存储不可用：请检查 OPS_SECRET_KEY')
      }
      throw error
    }
  })

  const rows = useMemo(
    () => [...(remote.data ?? [])].sort((a, b) => (a.sort || 0) - (b.sort || 0) || a.id.localeCompare(b.id)),
    [remote.data],
  )

  const defaultStation = rows.find((s) => s.is_default)
  const okCount = rows.filter((s) => testResults[s.id]?.ok).length
  const analyticsReadyCount = rows.filter((s) => Boolean(s.analytics_url && s.has_analytics_sk)).length

  function openAdd() {
    setEditing(null)
    setForm(emptyForm())
    setFormError('')
    setModalTest(null)
    setModalOpen(true)
  }

  function openEdit(row: OperateStation) {
    setEditing(row)
    setForm(formFromStation(row))
    setFormError('')
    setModalTest(null)
    setModalOpen(true)
  }

  async function quickTest(row: OperateStation) {
    toast('测试中…')
    try {
      const resp = await sendJSON<OperateTestResult>('POST', `${API}/test`, {
        id: row.id,
        base_url: row.base_url,
        uid: row.uid,
        sk: '',
      })
      setTestResults((prev) => ({ ...prev, [row.id]: resp }))
      toast(
        resp.ok
          ? `${row.name} 连通正常（${Number(resp.latency_ms) || 0}ms）`
          : `${row.name} 连通失败：${resp.message || '未知错误'}`,
        { type: resp.ok ? 'ok' : 'err' },
      )
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`测试请求失败：${msg}`, { type: 'err' })
    }
  }

  async function testInModal() {
    await testSub.run(async () => {
      setModalTest({ text: '测试中…', tone: 'muted' })
      try {
        const sk = form.skMode === 'change' ? form.sk.trim() : ''
        const body: Record<string, unknown> = {
          base_url: form.base_url.trim(),
          uid: Number.parseInt(form.uid, 10) || 0,
          sk,
        }
        if (!sk && editing) body.id = editing.id
        const resp = await sendJSON<OperateTestResult>('POST', `${API}/test`, body)
        setModalTest({
          text: resp.ok
            ? `连通正常（${Number(resp.latency_ms) || 0}ms）`
            : `连通失败：${resp.message || '未知错误'}`,
          tone: resp.ok ? 'good' : 'bad',
        })
      } catch (error) {
        const msg = describeError(error)
        if (msg) setModalTest({ text: `测试请求失败：${msg}`, tone: 'bad' })
      }
    })
  }

  async function saveStation() {
    setFormError('')
    const id = form.id.trim()
    const name = form.name.trim()
    const base_url = form.base_url.trim()
    const uid = Number.parseInt(form.uid, 10) || 0
    const sk = form.skMode === 'change' ? form.sk.trim() : ''
    const analytics_url = form.analytics_url.trim()
    const analytics_sk = form.analyticsSkMode === 'change' ? form.analytics_sk.trim() : ''
    const clear_analytics_sk = form.analyticsSkMode === 'clear'

    if (!id || !name || !base_url || uid <= 0) {
      setFormError('标识 id、名称、base_url 必填，且 uid 须大于 0')
      return
    }
    if (!editing && !sk) {
      setFormError('新增站点必须填写主站系统访问令牌')
      return
    }
    if (!clear_analytics_sk && analytics_sk && analytics_sk.length < 32) {
      setFormError('分析站嵌入 SK 长度不能少于 32 字节（需与分析站 ANALYTICS_EMBED_SKEY_SECRET 一致）')
      return
    }

    await saveSub.run(async () => {
      try {
        await sendJSON('POST', `${API}/stations`, {
          id,
          name,
          base_url,
          uid,
          sk,
          is_default: form.is_default,
          is_main: form.is_main,
          latmon_enabled: form.latmon_enabled,
          errmon_enabled: form.errmon_enabled,
          analytics_url,
          analytics_sk,
          clear_analytics_sk,
          sort: Number.parseInt(form.sort, 10) || 0,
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

  async function toggleStationMonitor(row: OperateStation, kind: 'latmon' | 'errmon', enable: boolean) {
    const label = kind === 'latmon' ? '延迟预警' : '报错监控'
    try {
      await sendJSON('POST', `${API}/stations`, {
        id: row.id,
        name: row.name,
        base_url: row.base_url,
        uid: row.uid,
        is_default: Boolean(row.is_default),
        is_main: Boolean(row.is_main),
        sort: row.sort || 0,
        sk: '',
        latmon_enabled: kind === 'latmon' ? enable : row.latmon_enabled !== false,
        errmon_enabled: kind === 'errmon' ? enable : row.errmon_enabled !== false,
      })
      toast(`${row.name}：${label}已${enable ? '开启' : '关闭'}`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`切换失败：${msg}`, { type: 'err' })
    }
  }

  async function deleteStation(row: OperateStation) {
    const ok = await confirm({
      title: '删除站点',
      message: `确认删除站点「${row.name}」？该操作不可恢复。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    try {
      await sendJSON('DELETE', `${API}/stations?id=${encodeURIComponent(row.id)}`)
      setTestResults((prev) => {
        const next = { ...prev }
        delete next[row.id]
        return next
      })
      toast(`已删除站点：${row.name}`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    }
  }

  async function checkSqlExec(id: string) {
    setSqlExecResults((prev) => ({ ...prev, [id]: { ...prev[id], loading: true } }))
    try {
      const data = await getJSON<SqlExecState>(`${API}/sql-exec?id=${encodeURIComponent(id)}`)
      setSqlExecResults((prev) => ({ ...prev, [id]: { ...data, loading: false } }))
    } catch (error) {
      const msg = describeError(error)
      setSqlExecResults((prev) => ({ ...prev, [id]: { available: false, message: msg || '检测失败', loading: false } }))
    }
  }

  async function toggleSqlExec(row: OperateStation, enable: boolean) {
    const ok = await confirm({
      title: enable ? '打开 SQL 执行' : '关闭 SQL 执行',
      message: enable
        ? `确认打开站点「${row.name}」主站的 SQL 执行总开关（SqlExecEnabled）？仍受主站 IP 白名单、审计和角色约束。`
        : `确认关闭站点「${row.name}」主站的 SQL 执行总开关？`,
      confirmText: enable ? '打开' : '关闭',
      danger: !enable,
    })
    if (!ok) return
    const prevState = sqlExecResults[row.id]
    setSqlExecResults((prev) => ({ ...prev, [row.id]: { ...prev[row.id], loading: true } }))
    try {
      const j = await sendJSON<SqlExecActionResp>('POST', `${API}/sql-exec`, { id: row.id, enabled: enable })
      if (j.ok === false) throw new Error(j.message || '切换失败')
      // 保留已缓存的 entries，防止切换开关后打开白名单丢失本地备注缓存。
      setSqlExecResults((prev) => ({
        ...prev,
        [row.id]: {
          ...prevState,
          loading: false,
          available: true,
          enabled: j.enabled,
          whitelist_empty: j.whitelist_empty,
          whitelist: j.whitelist || '',
        },
      }))
      let tip = `${row.name}：SQL 执行已${j.enabled ? '打开' : '关闭'}`
      if (j.enabled && j.whitelist_empty) tip += '（全局 IP 白名单为空，实际仍不可用）'
      toast(tip, { type: j.enabled && j.whitelist_empty ? 'err' : 'ok' })
    } catch (error) {
      const msg = describeError(error)
      setSqlExecResults((prev) => ({ ...prev, [row.id]: { available: false, message: msg || '切换失败', loading: false } }))
      if (msg) toast(`切换失败：${msg}`, { type: 'err' })
    }
  }

  function openWhitelist(row: OperateStation) {
    const state = sqlExecResults[row.id] || {}
    const entries = Array.isArray(state.entries)
      ? state.entries.map((item) => ({ ip: item.ip, note: item.note || '' }))
      : (state.whitelist || '')
          .split(',')
          .map((item) => item.trim())
          .filter(Boolean)
          .map((ip) => ({ ip, note: '' }))
    setWlStation(row)
    setWlEntries(entries)
  }

  function openWlRow(index: number) {
    const existing = index >= 0 ? wlEntries[index] : { ip: '', note: '' }
    setWlRowModal({ index, ip: existing.ip, note: existing.note, error: '' })
  }

  function commitWlRow() {
    if (!wlRowModal) return
    const ip = wlRowModal.ip.trim()
    const note = wlRowModal.note.trim()
    if (!ip) {
      setWlRowModal({ ...wlRowModal, error: 'IP 不能为空' })
      return
    }
    if (!isValidIPOrCIDR(ip)) {
      setWlRowModal({ ...wlRowModal, error: '不是合法的 IP 或 CIDR' })
      return
    }
    const dup = wlEntries.findIndex((entry, idx) => entry.ip === ip && idx !== wlRowModal.index)
    if (dup >= 0) {
      setWlRowModal({ ...wlRowModal, error: '该 IP 已存在' })
      return
    }
    setWlEntries((prev) => {
      if (wlRowModal.index >= 0) {
        return prev.map((item, idx) => (idx === wlRowModal.index ? { ip, note } : item))
      }
      return [...prev, { ip, note }]
    })
    setWlRowModal(null)
  }

  function appendLoopback() {
    setWlEntries((prev) => {
      const next = [...prev]
      for (const ip of ['127.0.0.1', '::1']) {
        if (!next.some((item) => item.ip === ip)) next.push({ ip, note: '本机回环' })
      }
      return next
    })
  }

  async function saveWhitelist() {
    if (!wlStation) return
    const target = wlStation
    await wlSaveSub.run(async () => {
      try {
        const j = await sendJSON<SqlExecActionResp>('POST', `${API}/sql-exec/whitelist`, {
          id: target.id,
          entries: wlEntries.map((item) => ({ ip: item.ip, note: item.note })),
        })
        if (j.ok === false) throw new Error(j.message || '保存失败')
        setSqlExecResults((prev) => ({
          ...prev,
          [target.id]: {
            available: true,
            enabled: j.enabled,
            whitelist_empty: j.whitelist_empty,
            whitelist: j.whitelist || '',
            entries: j.entries || [],
          },
        }))
        setWlStation(null)
        let tip = `${target.name}：白名单已保存`
        if (j.whitelist_empty) tip += '（当前为空，SQL 执行仍不可用）'
        else if (j.enabled === false) tip += '（总开关未打开，仍不可用）'
        toast(tip, { type: j.whitelist_empty || j.enabled === false ? 'err' : 'ok' })
      } catch (error) {
        const msg = describeError(error)
        if (msg) toast(`保存失败：${msg}`, { type: 'err' })
      }
    })
  }

  const columns: Column<OperateStation>[] = [
    { key: 'sort', title: '排序', width: '64px' },
    { key: 'id', title: '标识' },
    {
      key: 'name',
      title: '名称',
      mobile: 'primary',
      render: (row) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-medium text-ink">{row.name}</span>
          {row.is_default && <Badge tone="good">默认</Badge>}
          {row.is_main && <Badge tone="info">主站</Badge>}
        </div>
      ),
    },
    {
      key: 'base_url',
      title: '主站地址',
      wrap: true,
      render: (row) => <span className="font-mono text-xs text-slate-700">{row.base_url}</span>,
    },
    { key: 'uid', title: 'UID', width: '68px' },
    {
      key: 'sk_masked',
      title: '主站令牌',
      render: (row) => <code className="rounded bg-slate-100 px-1.5 py-0.5 text-xs">{row.sk_masked}</code>,
    },
    {
      key: 'analytics',
      title: '分析站嵌入',
      mobile: 'secondary',
      wrap: true,
      render: (row) => {
        const ready = Boolean(row.analytics_url && row.has_analytics_sk)
        if (!row.analytics_url && !row.has_analytics_sk) {
          return <Badge tone="neutral">未配置</Badge>
        }
        return (
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge tone={ready ? 'good' : 'warn'}>{ready ? '已就绪' : '配置不完整'}</Badge>
              {row.has_analytics_sk ? (
                <code className="rounded bg-slate-100 px-1.5 py-0.5 text-[11px]">{row.analytics_sk_masked}</code>
              ) : (
                <span className="text-xs text-amber-700">缺 SK</span>
              )}
            </div>
            {row.analytics_url ? (
              <div className="font-mono text-[11px] text-muted break-all">{row.analytics_url}</div>
            ) : (
              <div className="text-xs text-amber-700">缺分析站地址</div>
            )}
          </div>
        )
      },
    },
    {
      key: 'monitor',
      title: '定时监控',
      mobile: 'secondary',
      render: (row) => {
        const kind: 'latmon' | 'errmon' = row.is_main ? 'latmon' : 'errmon'
        const enabled = row.is_main ? row.latmon_enabled !== false : row.errmon_enabled !== false
        const text = row.is_main ? `延迟预警:${enabled ? '开' : '关'}` : `报错监控:${enabled ? '开' : '关'}`
        return (
          <div className="flex items-center gap-1.5">
            <Badge tone={enabled ? 'good' : 'neutral'}>{text}</Badge>
            <Btn
              size="sm"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void toggleStationMonitor(row, kind, !enabled)}
            >
              {enabled ? '关闭' : '开启'}
            </Btn>
          </div>
        )
      },
    },
    {
      key: 'conn',
      title: '连通状态',
      mobile: 'secondary',
      render: (row) => {
        const result = testResults[row.id]
        if (!result) return <Badge tone="neutral">未测试</Badge>
        return result.ok ? (
          <Badge tone="good">正常 {Number(result.latency_ms) || 0}ms</Badge>
        ) : (
          <span title={result.message || '连接异常'}>
            <Badge tone="bad">异常</Badge>
          </span>
        )
      },
    },
    {
      key: 'sqlexec',
      title: 'SQL 执行',
      render: (row) => {
        const state = sqlExecResults[row.id]
        if (!state) {
          return (
            <Btn
              size="sm"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void checkSqlExec(row.id)}
            >
              检测
            </Btn>
          )
        }
        if (state.loading) return <Badge tone="neutral">检测中…</Badge>
        if (!state.available) {
          return (
            <div className="flex items-center gap-1.5">
              <span title={state.message || '权限不足或不可用'}>
                <Badge tone="bad">不可用</Badge>
              </span>
              <Btn
                size="sm"
                disabled={!canWrite}
                title={!canWrite ? READONLY_TITLE : undefined}
                onClick={() => void checkSqlExec(row.id)}
              >
                重试
              </Btn>
            </div>
          )
        }
        return (
          <div className="flex flex-wrap items-center gap-1.5">
            {state.enabled ? (
              state.whitelist_empty ? (
                <span title="需配置 SqlExecGlobalAllowedIPs">
                  <Badge tone="warn">已开 · 白名单空</Badge>
                </span>
              ) : (
                <Badge tone="good">已开启</Badge>
              )
            ) : (
              <Badge tone="neutral">已关闭</Badge>
            )}
            <Btn
              size="sm"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void toggleSqlExec(row, !state.enabled)}
            >
              {state.enabled ? '关闭' : '打开'}
            </Btn>
            <Btn
              size="sm"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => openWhitelist(row)}
            >
              白名单
            </Btn>
          </div>
        )
      },
    },
  ]

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-5">
        <Metric label="已配置站点数" value={rows.length} />
        <Metric label="默认站点" value={defaultStation ? defaultStation.name : '未设置'} />
        <Metric
          label="已配分析站"
          value={`${analyticsReadyCount}/${rows.length}`}
          tone={analyticsReadyCount > 0 ? 'accent' : undefined}
        />
        <Metric label="连通正常数" value={okCount} tone={okCount > 0 ? 'good' : undefined} />
        <Metric
          label="加密密钥状态"
          value={secretMissing ? '未配置' : remote.data ? '正常' : '—'}
          tone={secretMissing ? 'bad' : remote.data ? 'good' : undefined}
        />
      </div>

      <ErrorBanner message={remote.error} onRetry={() => void remote.reload()} />

      <DataTable
        title="运营站点列表"
        rows={rows}
        columns={columns}
        rowKey={(row) => row.id}
        loading={remote.loading}
        empty="暂无站点配置，点击右上角新增"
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
            <Btn size="sm" disabled={!canWrite} title={!canWrite ? READONLY_TITLE : undefined} onClick={() => void quickTest(row)}>
              测试
            </Btn>
            <Btn size="sm" disabled={!canWrite} title={!canWrite ? READONLY_TITLE : undefined} onClick={() => openEdit(row)}>
              编辑
            </Btn>
            <Btn
              size="sm"
              variant="danger"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void deleteStation(row)}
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
          size="md"
          footer={
            <>
              <Btn onClick={() => setModalOpen(false)}>取消</Btn>
              <Btn disabled={!canWrite || testSub.busy} onClick={() => void testInModal()}>
                {testSub.busy ? '测试中…' : '测试连接'}
              </Btn>
              <Btn variant="primary" disabled={!canWrite || saveSub.busy} onClick={() => void saveStation()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Input
                label="标识 id *"
                value={form.id}
                disabled={Boolean(editing)}
                placeholder="如：cn / main / 1"
                onChange={(v) => setForm((f) => ({ ...f, id: v }))}
              />
              <Input
                label="名称 *"
                value={form.name}
                placeholder="如：智源业务站"
                onChange={(v) => setForm((f) => ({ ...f, name: v }))}
              />
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Input
                label="主站地址 (base_url) *"
                value={form.base_url}
                placeholder="https://api.example.com"
                className="sm:col-span-2"
                onChange={(v) => setForm((f) => ({ ...f, base_url: v }))}
              />
              <Input
                label="管理员 UID *"
                type="number"
                value={form.uid}
                placeholder="1"
                onChange={(v) => setForm((f) => ({ ...f, uid: v }))}
              />
            </div>

            {/* 主站系统访问令牌 */}
            {editing && form.skMode === 'keep' ? (
              <div className="space-y-1.5">
                <div className="text-xs font-medium text-muted">主站系统访问令牌</div>
                <div className="flex flex-wrap items-center gap-2">
                  <code className="rounded bg-slate-100 px-2 py-1 text-xs">{editing.sk_masked}</code>
                  <Btn size="sm" onClick={() => setForm((f) => ({ ...f, skMode: 'change', sk: '' }))}>
                    更换令牌
                  </Btn>
                </div>
              </div>
            ) : (
              <div className="space-y-2">
                <Input
                  label={editing ? '主站系统访问令牌' : '主站系统访问令牌 *'}
                  type="password"
                  value={form.sk}
                  placeholder="上游管理员「系统访问令牌」，非普通 API Key"
                  onChange={(v) => setForm((f) => ({ ...f, sk: v }))}
                />
                {editing && (
                  <Btn size="sm" onClick={() => setForm((f) => ({ ...f, skMode: 'keep', sk: '' }))}>
                    取消更换，保持不变
                  </Btn>
                )}
              </div>
            )}

            {/* 分析站嵌入配置区块 */}
            <div className="space-y-3 rounded-xl border border-line bg-slate-50/70 p-4">
              <div>
                <div className="text-sm font-semibold text-ink">分析站嵌入配置</div>
                <p className="mt-0.5 text-xs text-muted">
                  配置该站点对应分析站的 HTTPS 根地址与共享嵌入密钥后，即可在「经营总览 / 分类排行 / 账单中心 / 日志查询」切换查看该站数据。
                </p>
              </div>
              <Input
                label="分析站地址（可选）"
                value={form.analytics_url}
                placeholder="https://analytics.example.com（纯根地址，不含路径）"
                onChange={(v) => setForm((f) => ({ ...f, analytics_url: v }))}
              />
              {editing?.has_analytics_sk && form.analyticsSkMode === 'keep' ? (
                <div className="space-y-1.5">
                  <div className="text-xs font-medium text-muted">分析站嵌入 SK</div>
                  <div className="flex flex-wrap items-center gap-2">
                    <code className="rounded bg-white px-2 py-1 text-xs border border-line">{editing.analytics_sk_masked}</code>
                    <Btn size="sm" onClick={() => setForm((f) => ({ ...f, analyticsSkMode: 'change', analytics_sk: '' }))}>
                      更换 SK
                    </Btn>
                    <Btn size="sm" variant="danger" onClick={() => setForm((f) => ({ ...f, analyticsSkMode: 'clear', analytics_sk: '' }))}>
                      清除 SK
                    </Btn>
                  </div>
                </div>
              ) : editing?.has_analytics_sk && form.analyticsSkMode === 'clear' ? (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
                  <span>保存后将清除该站点的分析站嵌入 SK。</span>
                  <Btn size="sm" onClick={() => setForm((f) => ({ ...f, analyticsSkMode: 'keep', analytics_sk: '' }))}>
                    撤销清除
                  </Btn>
                </div>
              ) : (
                <div className="space-y-2">
                  <Input
                    label="分析站嵌入 SK（可选，≥32 字节）"
                    type="password"
                    value={form.analytics_sk}
                    placeholder="需与对应分析站 ANALYTICS_EMBED_SKEY_SECRET 一致（静态 AES 加密存储）"
                    onChange={(v) => setForm((f) => ({ ...f, analytics_sk: v }))}
                  />
                  {editing?.has_analytics_sk && (
                    <Btn size="sm" onClick={() => setForm((f) => ({ ...f, analyticsSkMode: 'keep', analytics_sk: '' }))}>
                      取消更换，保持不变
                    </Btn>
                  )}
                </div>
              )}
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Select
                label="是否默认站点"
                value={String(form.is_default)}
                options={[
                  ['false', '否'],
                  ['true', '是'],
                ]}
                onChange={(v) => setForm((f) => ({ ...f, is_default: v === 'true' }))}
              />
              <Select
                label="是否主站（上游追链范围）"
                value={String(form.is_main)}
                options={[
                  ['false', '否（业务站）'],
                  ['true', '是（主站）'],
                ]}
                onChange={(v) => setForm((f) => ({ ...f, is_main: v === 'true' }))}
              />
              <Select
                label="延迟预警定时拉取（主站生效）"
                value={String(form.latmon_enabled)}
                options={[
                  ['true', '开启'],
                  ['false', '关闭'],
                ]}
                onChange={(v) => setForm((f) => ({ ...f, latmon_enabled: v === 'true' }))}
              />
              <Select
                label="报错监控定时拉取（业务站生效）"
                value={String(form.errmon_enabled)}
                options={[
                  ['true', '开启'],
                  ['false', '关闭'],
                ]}
                onChange={(v) => setForm((f) => ({ ...f, errmon_enabled: v === 'true' }))}
              />
              <Input
                label="排序 sort"
                type="number"
                value={form.sort}
                onChange={(v) => setForm((f) => ({ ...f, sort: v }))}
              />
            </div>

            {modalTest && (
              <div
                className={cx(
                  'rounded-lg px-3 py-2 text-xs',
                  modalTest.tone === 'good'
                    ? 'bg-emerald-50 text-emerald-700'
                    : modalTest.tone === 'bad'
                      ? 'bg-rose-50 text-rose-700'
                      : 'bg-slate-100 text-muted',
                )}
              >
                {modalTest.text}
              </div>
            )}
          </div>
        </Modal>
      )}

      {wlStation && (
        <Modal
          title={`配置 SQL 执行 IP 白名单 · ${wlStation.name}`}
          onClose={() => setWlStation(null)}
          mode="form"
          size="md"
          footer={
            <>
              <Btn onClick={() => setWlStation(null)}>取消</Btn>
              <Btn variant="primary" disabled={!canWrite || wlSaveSub.busy} onClick={() => void saveWhitelist()}>
                {wlSaveSub.busy ? '保存中…' : '保存白名单'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <p className="text-xs text-muted">
              每行一个主站视角看到的 ops-site 出口 IP 或 CIDR，可为每行加备注。空白名单时即使总开关已打开也不可用。
            </p>
            {wlEntries.length === 0 ? (
              <div className="rounded-lg border border-dashed border-line p-6 text-center text-xs text-muted">
                暂无 IP，点击下方「添加 IP」
              </div>
            ) : (
              <div className="overflow-x-auto rounded-lg border border-line">
                <table>
                  <thead>
                    <tr>
                      <th>IP / CIDR</th>
                      <th>备注</th>
                      <th className="text-right">操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    {wlEntries.map((entry, idx) => (
                      <tr key={`${entry.ip}-${idx}`}>
                        <td className="font-mono text-xs">{entry.ip}</td>
                        <td className="text-xs">{entry.note || <span className="text-muted">—</span>}</td>
                        <td className="text-right">
                          <div className="flex justify-end gap-1.5">
                            <Btn size="sm" onClick={() => openWlRow(idx)}>
                              编辑
                            </Btn>
                            <Btn
                              size="sm"
                              variant="danger"
                              onClick={() => setWlEntries((prev) => prev.filter((_, i) => i !== idx))}
                            >
                              删除
                            </Btn>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            <div className="flex flex-wrap items-center gap-2">
              <Btn size="sm" variant="primary" icon="plus" disabled={!canWrite} onClick={() => openWlRow(-1)}>
                添加 IP
              </Btn>
              <Btn size="sm" disabled={!canWrite} onClick={appendLoopback}>
                + 本机回环
              </Btn>
              <span className="text-xs text-muted">支持单个 IP 或 CIDR</span>
            </div>
          </div>
        </Modal>
      )}

      {wlRowModal && (
        <Modal
          title={wlRowModal.index >= 0 ? '编辑 IP' : '添加 IP'}
          onClose={() => setWlRowModal(null)}
          mode="form"
          size="sm"
          footer={
            <>
              <Btn onClick={() => setWlRowModal(null)}>取消</Btn>
              <Btn variant="primary" onClick={commitWlRow}>
                确定
              </Btn>
            </>
          }
        >
          <div className="space-y-3">
            <Input
              label="IP / CIDR *"
              value={wlRowModal.ip}
              placeholder="例如 10.0.0.1 或 10.0.0.0/8"
              error={wlRowModal.error}
              onChange={(v) => setWlRowModal((cur) => (cur ? { ...cur, ip: v, error: '' } : null))}
            />
            <Input
              label="备注（可空）"
              value={wlRowModal.note}
              placeholder="例如 办公室出口"
              onChange={(v) => setWlRowModal((cur) => (cur ? { ...cur, note: v } : null))}
              onEnter={commitWlRow}
            />
          </div>
        </Modal>
      )}
    </div>
  )
}
