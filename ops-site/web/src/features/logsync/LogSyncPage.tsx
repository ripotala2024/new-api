import { useEffect, useMemo, useState } from 'react'
import { useCanWrite } from '../../app/context'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { Drawer, Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, Metric, PageHeader, Select, Switch, cx, type SelectOption } from '../../components/ui'
import { describeError, getJSON, sendJSON } from '../../lib/api'
import { formatDateTimeSeconds, thousands } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import {
  LAG_ALERT_SEC,
  LOGSYNC_NAV_ID,
  LOG_TYPE_OPTIONS,
  READONLY_TITLE,
  type LogSyncRule,
  type LogSyncRulesResponse,
  type LogSyncStation,
  type LogSyncStationsResponse,
  type ManualRunRecord,
  type RunRuleResponse,
} from './types'

const API = '/f/logsync/api'
const POLL_MS = 30_000

type RuleForm = {
  name: string
  src_station: string
  dst_station: string
  log_type: string
  enabled: boolean
}

function emptyRuleForm(): RuleForm {
  return {
    name: '',
    src_station: '',
    dst_station: '',
    log_type: '2',
    enabled: true,
  }
}

function isStaleStation(name: string) {
  return name.includes('（已失效）')
}

function formatLag(cursorSec: number, nowSec: number) {
  if (!cursorSec) return ''
  const diff = Math.max(0, nowSec - cursorSec)
  if (diff < 90) return `滞后 ${diff} 秒`
  if (diff < 5400) return `滞后 ${Math.round(diff / 60)} 分钟`
  if (diff < 172800) return `滞后 ${Math.round(diff / 3600)} 小时`
  return `滞后 ${Math.round(diff / 86400)} 天`
}

function isBehind(cursorSec: number, nowSec: number) {
  if (!cursorSec) return false
  return nowSec - cursorSec > LAG_ALERT_SEC
}

function toDatetimeLocalValue(sec: number) {
  const date = new Date(sec * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function StatusBadge({ rule }: { rule: LogSyncRule }) {
  if (!rule.enabled) return <Badge tone="neutral">已停用</Badge>
  if (rule.last_status === 'failed') return <Badge tone="bad">失败</Badge>
  if (rule.last_status === 'running') return <Badge tone="info">同步中</Badge>
  if (rule.last_status === 'ok') return <Badge tone="good">运行中</Badge>
  return <Badge tone="neutral">待运行</Badge>
}

function StationLabel({ name }: { name: string }) {
  const stale = isStaleStation(name)
  return (
    <span className={cx('font-medium', stale ? 'text-rose-600' : 'text-ink')}>
      {name || '—'}
    </span>
  )
}

function buildStationOptions(stations: LogSyncStation[], currentId: string, currentName?: string): SelectOption[] {
  const options: SelectOption[] = [
    ['', '请选择站点'],
    ...stations.map((s): SelectOption => [s.id, `${s.name || s.id}${s.is_main ? '（主站）' : ''}`]),
  ]
  if (currentId && !stations.some((s) => s.id === currentId)) {
    options.push([currentId, currentName || `${currentId}（已失效）`])
  }
  return options
}

export function LogSyncPage() {
  const canWrite = useCanWrite(LOGSYNC_NAV_ID)
  const { toast, confirm } = useFeedback()

  const stationsRemote = useRemote('logsync:stations', (signal) =>
    getJSON<LogSyncStationsResponse>(`${API}/stations`, { signal }).then((res) => res.stations ?? []),
  )
  const rulesRemote = useRemote(
    'logsync:rules',
    (signal) => getJSON<LogSyncRulesResponse>(`${API}/rules`, { signal }).then((res) => res.rules ?? []),
    { pollMs: POLL_MS },
  )

  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    setNowSec(Math.floor(Date.now() / 1000))
  }, [rulesRemote.data])
  useEffect(() => {
    const timer = window.setInterval(() => setNowSec(Math.floor(Date.now() / 1000)), 15_000)
    return () => window.clearInterval(timer)
  }, [])

  const stations = stationsRemote.data ?? []
  const rules = rulesRemote.data ?? []

  // 新增 / 编辑规则弹窗
  const [ruleModalOpen, setRuleModalOpen] = useState(false)
  const [editingRule, setEditingRule] = useState<LogSyncRule | null>(null)
  const [form, setForm] = useState<RuleForm>(emptyRuleForm)
  const [formError, setFormError] = useState('')
  const saveSub = useSubmitting()

  // 重置同步位点弹窗
  const [resetTarget, setResetTarget] = useState<LogSyncRule | null>(null)
  const [resetAt, setResetAt] = useState('')
  const [resetError, setResetError] = useState('')
  const resetSub = useSubmitting()

  // 规则详情与运行记录抽屉
  const [detailRuleId, setDetailRuleId] = useState<number | null>(null)
  const [runHistory, setRunHistory] = useState<Record<number, ManualRunRecord[]>>({})

  // 行内异步操作态
  const [runningIds, setRunningIds] = useState<Record<number, boolean>>({})
  const [togglingIds, setTogglingIds] = useState<Record<number, boolean>>({})
  const [deletingIds, setDeletingIds] = useState<Record<number, boolean>>({})

  const detailRule = useMemo(
    () => (detailRuleId === null ? null : rules.find((r) => r.id === detailRuleId) ?? null),
    [detailRuleId, rules],
  )

  const summary = useMemo(() => {
    let enabledCount = 0
    let failedCount = 0
    let behindCount = 0
    let totalSynced = 0
    let latestRunAt = 0
    for (const r of rules) {
      if (r.enabled) {
        enabledCount += 1
        if (r.last_status === 'failed') failedCount += 1
        if (isBehind(r.cursor_sec, nowSec)) behindCount += 1
      }
      totalSynced += r.synced_total || 0
      if (r.last_run_at > latestRunAt) latestRunAt = r.last_run_at
    }
    return {
      total: rules.length,
      enabledCount,
      disabledCount: rules.length - enabledCount,
      failedCount,
      behindCount,
      alertCount: failedCount + behindCount,
      totalSynced,
      latestRunAt,
    }
  }, [rules, nowSec])

  const srcStationOptions = useMemo(
    () => buildStationOptions(stations, form.src_station, editingRule?.src_station_name),
    [stations, form.src_station, editingRule?.src_station_name],
  )
  const dstStationOptions = useMemo(
    () => buildStationOptions(stations, form.dst_station, editingRule?.dst_station_name),
    [stations, form.dst_station, editingRule?.dst_station_name],
  )

  async function refreshAll() {
    await Promise.all([stationsRemote.reload(), rulesRemote.reload()])
  }

  function openNewRule() {
    setEditingRule(null)
    setForm(emptyRuleForm())
    setFormError('')
    setRuleModalOpen(true)
  }

  function openEditRule(rule: LogSyncRule) {
    setEditingRule(rule)
    setForm({
      name: rule.name || '',
      src_station: rule.src_station,
      dst_station: rule.dst_station,
      log_type: String(rule.log_type),
      enabled: Boolean(rule.enabled),
    })
    setFormError('')
    setRuleModalOpen(true)
  }

  function closeRuleModal() {
    setRuleModalOpen(false)
    setEditingRule(null)
    setFormError('')
  }

  async function saveRule() {
    setFormError('')
    if (!form.src_station || !form.dst_station) {
      setFormError('请选择源站与目标站')
      return
    }
    if (form.src_station === form.dst_station) {
      setFormError('源站与目标站不能相同')
      return
    }
    const payload = {
      name: form.name.trim(),
      src_station: form.src_station,
      dst_station: form.dst_station,
      log_type: Number.parseInt(form.log_type, 10),
      enabled: form.enabled,
    }
    await saveSub.run(async () => {
      try {
        if (editingRule) {
          await sendJSON('PUT', `${API}/rules/${editingRule.id}`, payload)
        } else {
          await sendJSON('POST', `${API}/rules`, payload)
        }
        closeRuleModal()
        toast('已保存', { type: 'ok' })
        await rulesRemote.reload()
      } catch (err) {
        const msg = describeError(err)
        if (msg) setFormError(`保存失败：${msg}`)
      }
    })
  }

  function openResetModal(rule: LogSyncRule) {
    setResetTarget(rule)
    setResetAt('')
    setResetError('')
  }

  function closeResetModal() {
    setResetTarget(null)
    setResetAt('')
    setResetError('')
  }

  async function confirmReset() {
    if (!resetTarget) return
    setResetError('')
    let cursorSec = 0
    if (resetAt.trim()) {
      const ms = new Date(resetAt).getTime()
      if (!Number.isFinite(ms) || ms < 0) {
        setResetError('时间格式无效，请重新选择')
        return
      }
      cursorSec = Math.floor(ms / 1000)
    }
    const targetId = resetTarget.id
    await resetSub.run(async () => {
      try {
        await sendJSON('POST', `${API}/rules/${targetId}/reset`, { cursor_sec: cursorSec })
        closeResetModal()
        toast('位点已重置', { type: 'ok' })
        await rulesRemote.reload()
      } catch (err) {
        const msg = describeError(err)
        if (msg) setResetError(`重置失败：${msg}`)
      }
    })
  }

  async function runRule(rule: LogSyncRule) {
    if (runningIds[rule.id]) return
    setRunningIds((state) => ({ ...state, [rule.id]: true }))
    try {
      const body = await sendJSON<RunRuleResponse>('POST', `${API}/rules/${rule.id}/run`)
      const stat = body?.stat
      const fetched = stat?.fetched ?? 0
      const inserted = stat?.inserted ?? 0
      const skipped = stat?.skipped ?? 0
      setRunHistory((prev) => ({
        ...prev,
        [rule.id]: [{ at: Math.floor(Date.now() / 1000), ok: true, stat }, ...(prev[rule.id] ?? [])].slice(0, 10),
      }))
      toast(`同步完成：拉取 ${fetched} 条，写入 ${inserted} 条，跳过 ${skipped} 条`, { type: 'ok', duration: 3200 })
      await rulesRemote.reload()
    } catch (err) {
      const msg = describeError(err)
      if (msg) {
        setRunHistory((prev) => ({
          ...prev,
          [rule.id]: [{ at: Math.floor(Date.now() / 1000), ok: false, error: msg }, ...(prev[rule.id] ?? [])].slice(0, 10),
        }))
        toast(`同步失败：${msg}`, { type: 'err', duration: 3500 })
      }
      await rulesRemote.reload()
    } finally {
      setRunningIds((state) => {
        const next = { ...state }
        delete next[rule.id]
        return next
      })
    }
  }

  async function toggleRule(rule: LogSyncRule) {
    if (togglingIds[rule.id]) return
    setTogglingIds((state) => ({ ...state, [rule.id]: true }))
    try {
      await sendJSON('POST', `${API}/rules/${rule.id}/toggle`, { enabled: !rule.enabled })
      toast(rule.enabled ? '已停用' : '已启用', { type: 'ok' })
      await rulesRemote.reload()
    } catch (err) {
      const msg = describeError(err)
      if (msg) toast(`操作失败：${msg}`, { type: 'err' })
    } finally {
      setTogglingIds((state) => {
        const next = { ...state }
        delete next[rule.id]
        return next
      })
    }
  }

  async function deleteRule(rule: LogSyncRule) {
    if (deletingIds[rule.id]) return
    const ok = await confirm({
      title: '删除同步规则',
      message: `确认删除规则「${rule.name || '(未命名)'}」？已归档到目标站的日志不会被删除，仅停止后续同步。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    setDeletingIds((state) => ({ ...state, [rule.id]: true }))
    try {
      await sendJSON('DELETE', `${API}/rules/${rule.id}`)
      if (detailRuleId === rule.id) setDetailRuleId(null)
      toast('已删除', { type: 'ok' })
      await rulesRemote.reload()
    } catch (err) {
      const msg = describeError(err)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    } finally {
      setDeletingIds((state) => {
        const next = { ...state }
        delete next[rule.id]
        return next
      })
    }
  }

  async function copyText(text: string, label: string) {
    try {
      await navigator.clipboard.writeText(text)
      toast(`已复制${label}`, { type: 'ok' })
    } catch {
      toast('复制失败，请手动复制', { type: 'err' })
    }
  }

  const columns: Column<LogSyncRule>[] = [
    {
      key: 'name',
      title: '名称',
      mobile: 'primary',
      render: (rule) => (
        <button
          type="button"
          className="text-left font-medium text-ink hover:text-accent hover:underline"
          onClick={() => setDetailRuleId(rule.id)}
        >
          {rule.name || '(未命名)'}
        </button>
      ),
    },
    {
      key: 'route',
      title: '同步方向',
      mobile: 'secondary',
      render: (rule) => (
        <div className="inline-flex flex-wrap items-center gap-1.5">
          <StationLabel name={rule.src_station_name} />
          <Icon name="arrow" size={14} className="text-muted" />
          <StationLabel name={rule.dst_station_name} />
        </div>
      ),
    },
    {
      key: 'log_type_name',
      title: '日志类型',
      mobile: 'secondary',
      render: (rule) => <Badge tone="info">{rule.log_type_name}</Badge>,
    },
    {
      key: 'status',
      title: '状态',
      mobile: 'secondary',
      render: (rule) => <StatusBadge rule={rule} />,
    },
    {
      key: 'cursor_sec',
      title: '同步进度',
      mobile: 'fold',
      render: (rule) => {
        const lag = formatLag(rule.cursor_sec, nowSec)
        const behind = isBehind(rule.cursor_sec, nowSec)
        return (
          <div className="flex flex-col gap-0.5">
            <span className="num text-ink">{formatDateTimeSeconds(rule.cursor_sec)}</span>
            {lag && (
              <span className={cx('text-xs', behind ? 'font-medium text-rose-600' : 'text-muted')}>
                {lag}
              </span>
            )}
          </div>
        )
      },
    },
    {
      key: 'synced_total',
      title: '累计条数',
      align: 'right',
      mobile: 'primary',
      render: (rule) => <span className="num font-medium">{thousands(rule.synced_total || 0)}</span>,
    },
    {
      key: 'last_run_at',
      title: '最近运行',
      mobile: 'fold',
      wrap: true,
      render: (rule) => (
        <div className="flex max-w-[260px] flex-col gap-0.5">
          <span className="num text-ink">{formatDateTimeSeconds(rule.last_run_at)}</span>
          {rule.last_error && (
            <button
              type="button"
              title={rule.last_error}
              onClick={() => setDetailRuleId(rule.id)}
              className="truncate text-left text-xs text-rose-600 hover:underline"
            >
              {rule.last_error}
            </button>
          )}
        </div>
      ),
    },
  ]

  const detailHistory = detailRule ? runHistory[detailRule.id] ?? [] : []

  return (
    <div className="space-y-4">
      <PageHeader
        title="日志同步"
        description={
          <>
            跨站日志归档 · 按规则定时把源站日志拉取并写入目标站，按{' '}
            <code className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-xs text-ink">(site, request_id)</code>{' '}
            幂等去重，重复投递不会产生重复记录
          </>
        }
        badge={
          rulesRemote.refreshing ? (
            <Badge tone="info">刷新中…</Badge>
          ) : (
            <Badge tone="neutral">每 30 秒自动刷新</Badge>
          )
        }
        extra={
          <>
            <Btn
              size="sm"
              icon="refresh"
              disabled={rulesRemote.refreshing || stationsRemote.refreshing}
              onClick={() => void refreshAll()}
            >
              刷新
            </Btn>
            <Btn
              size="sm"
              variant="primary"
              icon="plus"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={openNewRule}
            >
              新增规则
            </Btn>
          </>
        }
      />

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Metric
          label="同步规则"
          value={thousands(summary.total)}
          unit="条"
          small={`已启用 ${summary.enabledCount} · 已停用 ${summary.disabledCount}`}
        />
        <Metric
          label="失败规则"
          value={thousands(summary.failedCount)}
          unit="条"
          tone={summary.failedCount > 0 ? 'bad' : 'good'}
          small={summary.failedCount > 0 ? '点击对应规则查看详细报错' : '已启用规则运行正常'}
        />
        <Metric
          label="位点落后 (>10分钟)"
          value={thousands(summary.behindCount)}
          unit="条"
          tone={summary.behindCount > 0 ? 'warn' : 'good'}
          small="仅统计已启用规则的游标滞后"
        />
        <Metric
          label="累计已同步"
          value={thousands(summary.totalSynced)}
          unit="条"
          tone="accent"
          small={`最近运行：${formatDateTimeSeconds(summary.latestRunAt)}`}
        />
      </div>

      <ErrorBanner
        message={stationsRemote.error ? `站点列表加载失败：${stationsRemote.error}` : ''}
        onRetry={() => void stationsRemote.reload()}
      />
      <ErrorBanner
        message={rulesRemote.error ? `同步规则加载失败：${rulesRemote.error}` : ''}
        onRetry={() => void rulesRemote.reload()}
      />

      <DataTable
        title="同步规则"
        rows={rules}
        columns={columns}
        rowKey={(rule) => String(rule.id)}
        loading={rulesRemote.loading}
        empty="暂无同步规则，点右上「新增规则」创建"
        actions={(rule) => {
          const running = Boolean(runningIds[rule.id])
          const toggling = Boolean(togglingIds[rule.id])
          return (
            <>
              <Btn size="sm" onClick={() => setDetailRuleId(rule.id)}>
                详情
              </Btn>
              <Btn
                size="sm"
                icon="sync"
                disabled={!canWrite || running}
                title={!canWrite ? READONLY_TITLE : undefined}
                onClick={() => void runRule(rule)}
              >
                {running ? '同步中…' : '立即同步'}
              </Btn>
              <Btn
                size="sm"
                disabled={!canWrite || toggling}
                title={!canWrite ? READONLY_TITLE : undefined}
                onClick={() => void toggleRule(rule)}
              >
                {rule.enabled ? '停用' : '启用'}
              </Btn>
              <Btn
                size="sm"
                disabled={!canWrite}
                title={!canWrite ? READONLY_TITLE : undefined}
                onClick={() => openEditRule(rule)}
              >
                编辑
              </Btn>
              <Btn
                size="sm"
                disabled={!canWrite}
                title={!canWrite ? READONLY_TITLE : undefined}
                onClick={() => openResetModal(rule)}
              >
                重置位点
              </Btn>
              <Btn
                size="sm"
                variant="danger"
                disabled={!canWrite || Boolean(deletingIds[rule.id])}
                title={!canWrite ? READONLY_TITLE : undefined}
                onClick={() => void deleteRule(rule)}
              >
                {deletingIds[rule.id] ? '删除中…' : '删除'}
              </Btn>
            </>
          )
        }}
      />

      {ruleModalOpen && (
        <Modal
          title={editingRule ? '编辑同步规则' : '新增同步规则'}
          onClose={closeRuleModal}
          mode="form"
          size="md"
          footer={
            <>
              <Btn onClick={closeRuleModal}>取消</Btn>
              <Btn variant="primary" disabled={!canWrite || saveSub.busy} onClick={() => void saveRule()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />
            <Input
              label="规则名称"
              value={form.name}
              placeholder="例如：业务站 → 归档主站"
              onChange={(v) => setForm((f) => ({ ...f, name: v }))}
            />
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Select
                label="源站（日志来源）*"
                value={form.src_station}
                options={srcStationOptions}
                onChange={(v) => setForm((f) => ({ ...f, src_station: v }))}
              />
              <Select
                label="目标站（归档写入）*"
                value={form.dst_station}
                options={dstStationOptions}
                onChange={(v) => setForm((f) => ({ ...f, dst_station: v }))}
              />
            </div>
            <Select
              label="日志类型"
              value={form.log_type}
              options={LOG_TYPE_OPTIONS}
              onChange={(v) => setForm((f) => ({ ...f, log_type: v }))}
            />
            <Switch
              checked={form.enabled}
              label="保存后立即启用"
              onChange={(v) => setForm((f) => ({ ...f, enabled: v }))}
            />
            <div className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-relaxed text-amber-800">
              目标站需开放 <code className="rounded bg-amber-100/80 px-1 py-0.5 font-mono">POST /api/log/batch</code>{' '}
              且所配 SK 具备 root 权限。写入的日志会带上源站标识，与目标站自产日志共存于同一张表。
            </div>
          </div>
        </Modal>
      )}

      {resetTarget && (
        <Modal
          title="重置同步位点"
          onClose={closeResetModal}
          mode="form"
          size="sm"
          footer={
            <>
              <Btn onClick={closeResetModal}>取消</Btn>
              <Btn variant="danger" disabled={!canWrite || resetSub.busy} onClick={() => void confirmReset()}>
                {resetSub.busy ? '重置中…' : '重置'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={resetError} onClose={() => setResetError('')} />
            <div className="rounded-lg bg-slate-50 px-3 py-2.5 text-xs text-muted">
              <div className="font-medium text-ink">{resetTarget.name || '(未命名)'}</div>
              <div className="mt-1">
                当前位点：<span className="num text-ink">{formatDateTimeSeconds(resetTarget.cursor_sec)}</span>
              </div>
            </div>
            <Input
              label="从该时刻起重新同步"
              type="datetime-local"
              value={resetAt}
              onChange={setResetAt}
            />
            <div className="flex flex-wrap gap-1.5">
              <Btn size="sm" onClick={() => setResetAt('')}>
                留空（首次运行态）
              </Btn>
              <Btn size="sm" onClick={() => setResetAt(toDatetimeLocalValue(Math.floor(Date.now() / 1000) - 3600))}>
                1 小时前
              </Btn>
              <Btn size="sm" onClick={() => setResetAt(toDatetimeLocalValue(Math.floor(Date.now() / 1000) - 6 * 3600))}>
                6 小时前
              </Btn>
              <Btn size="sm" onClick={() => setResetAt(toDatetimeLocalValue(Math.floor(Date.now() / 1000) - 24 * 3600))}>
                24 小时前
              </Btn>
            </div>
            <div className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-relaxed text-amber-800">
              已同步过的日志会被目标站按幂等键跳过，不会重复写入。单轮回溯跨度上限 1 小时，位点置得较早时需多轮才能追平。留空表示回到「首次运行」态（仅补最近 5 分钟）。
            </div>
          </div>
        </Modal>
      )}

      {detailRule && (
        <Drawer
          title={detailRule.name || '(未命名)'}
          subtitle={`规则 #${detailRule.id} · ${detailRule.src_station_name} → ${detailRule.dst_station_name}`}
          onClose={() => setDetailRuleId(null)}
          width="max-w-2xl"
        >
          <div className="space-y-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <StatusBadge rule={detailRule} />
                <Badge tone="info">{detailRule.log_type_name}</Badge>
                {detailRule.cursor_sec > 0 && (
                  <Badge tone={isBehind(detailRule.cursor_sec, nowSec) ? 'bad' : 'neutral'}>
                    {formatLag(detailRule.cursor_sec, nowSec)}
                  </Badge>
                )}
              </div>
              {canWrite && (
                <div className="flex flex-wrap gap-2">
                  <Btn
                    size="sm"
                    icon="sync"
                    disabled={Boolean(runningIds[detailRule.id])}
                    onClick={() => void runRule(detailRule)}
                  >
                    {runningIds[detailRule.id] ? '同步中…' : '立即同步'}
                  </Btn>
                  <Btn size="sm" onClick={() => openResetModal(detailRule)}>
                    重置位点
                  </Btn>
                </div>
              )}
            </div>

            <dl className="grid grid-cols-1 gap-3 rounded-xl border border-line bg-slate-50/70 p-4 text-sm sm:grid-cols-2">
              <div>
                <dt className="text-xs text-muted">源站</dt>
                <dd className="mt-1">
                  <StationLabel name={detailRule.src_station_name} />{' '}
                  <span className="font-mono text-xs text-muted">({detailRule.src_station})</span>
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted">目标站</dt>
                <dd className="mt-1">
                  <StationLabel name={detailRule.dst_station_name} />{' '}
                  <span className="font-mono text-xs text-muted">({detailRule.dst_station})</span>
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted">当前位点 (cursor_sec)</dt>
                <dd className="num mt-1 font-medium text-ink">
                  {formatDateTimeSeconds(detailRule.cursor_sec)}
                  {detailRule.cursor_sec > 0 && (
                    <span className="ml-1.5 font-mono text-xs font-normal text-muted">({detailRule.cursor_sec})</span>
                  )}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted">累计已同步</dt>
                <dd className="num mt-1 font-medium text-ink">{thousands(detailRule.synced_total || 0)} 条</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">最近运行</dt>
                <dd className="num mt-1 text-ink">{formatDateTimeSeconds(detailRule.last_run_at)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">最后更新</dt>
                <dd className="num mt-1 text-ink">{formatDateTimeSeconds(detailRule.updated_at)}</dd>
              </div>
            </dl>

            <section className="space-y-2">
              <div className="flex items-center justify-between">
                <h4 className="text-sm font-semibold text-ink">最近运行错误</h4>
                {detailRule.last_error && (
                  <Btn size="sm" icon="copy" onClick={() => void copyText(detailRule.last_error, '错误信息')}>
                    复制
                  </Btn>
                )}
              </div>
              {detailRule.last_error ? (
                <pre className="max-h-60 overflow-auto rounded-lg border border-rose-200 bg-rose-50 p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-rose-800">
                  {detailRule.last_error}
                </pre>
              ) : (
                <div className="rounded-lg border border-line bg-slate-50 px-3 py-2.5 text-xs text-muted">
                  最近一次运行无错误记录。
                </div>
              )}
            </section>

            <section className="space-y-2">
              <div className="flex items-center justify-between">
                <h4 className="text-sm font-semibold text-ink">本次会话手动触发记录</h4>
                <span className="text-xs text-muted">服务端持久化最近一次运行状态与累计计数</span>
              </div>
              {detailHistory.length === 0 ? (
                <div className="rounded-lg border border-line bg-slate-50 px-3 py-4 text-center text-xs text-muted">
                  本次会话尚未手动触发该规则；点击「立即同步」后可在此查看单轮拉取/写入/跳过统计。
                </div>
              ) : (
                <div className="divide-y divide-line rounded-xl border border-line bg-white">
                  {detailHistory.map((item, idx) => (
                    <div key={`${item.at}-${idx}`} className="space-y-1.5 p-3 text-xs">
                      <div className="flex items-center justify-between gap-2">
                        <Badge tone={item.ok ? 'good' : 'bad'}>{item.ok ? '成功' : '失败'}</Badge>
                        <span className="num text-muted">{formatDateTimeSeconds(item.at)}</span>
                      </div>
                      {item.ok && item.stat ? (
                        <div className="flex flex-wrap gap-x-4 gap-y-1 text-ink">
                          <span>拉取 <b className="num">{thousands(item.stat.fetched)}</b></span>
                          <span>写入 <b className="num text-emerald-700">{thousands(item.stat.inserted)}</b></span>
                          <span>跳过 <b className="num text-muted">{thousands(item.stat.skipped)}</b></span>
                          <span className="text-muted">
                            窗口：{formatDateTimeSeconds(item.stat.from_sec)} ~ {formatDateTimeSeconds(item.stat.to_sec)}
                          </span>
                        </div>
                      ) : (
                        <div className="break-words text-rose-700">{item.error || '同步失败'}</div>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </section>
          </div>
        </Drawer>
      )}
    </div>
  )
}
