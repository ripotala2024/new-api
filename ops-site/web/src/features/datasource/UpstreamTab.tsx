import { useEffect, useMemo, useRef, useState } from 'react'
import { DataTable, type Column, type SortState } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, Select, Switch, cx } from '../../components/ui'
import { describeError, getJSON, redirectToLogin, sendJSON } from '../../lib/api'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import {
  READONLY_TITLE,
  type UpstreamImportCommit,
  type UpstreamImportPreview,
  type UpstreamTarget,
  type UpstreamTargetsResponse,
  type UpstreamTestResult,
} from './types'

const API = '/f/datasource/api/upstream'

const SITE_TYPE_OPTIONS = [
  ['new-api', 'new-api'],
  ['sub2api', 'sub2api'],
  ['rpa', 'rpa'],
  ['kimi', 'kimi'],
  ['teamo', 'teamo'],
  ['kiro', 'kiro 号池'],
  ['tinsura', 'tinsura 万数'],
] as const

const RPA_CURRENCY_OPTIONS = [
  ['', '默认'],
  ['USD', 'USD ($)'],
  ['CNY', 'CNY (¥)'],
] as const

type UpstreamForm = {
  id: number | null
  name: string
  alias: string
  base_url: string
  sk: string
  enabled: boolean
  user_id: string
  site_type: string
  rpa_currency: string
  star_marked: boolean
  login_url_pattern: string
}

function emptyForm(): UpstreamForm {
  return {
    id: null,
    name: '',
    alias: '',
    base_url: '',
    sk: '',
    enabled: true,
    user_id: '',
    site_type: 'new-api',
    rpa_currency: '',
    star_marked: false,
    login_url_pattern: '',
  }
}

type RowTestNote = { text: string; tone: 'muted' | 'good' | 'bad' }

async function postFormData<T>(url: string, fd: FormData): Promise<T> {
  const response = await fetch(url, { method: 'POST', credentials: 'same-origin', body: fd })
  if (response.status === 401 || (response.redirected && new URL(response.url).pathname === '/login')) {
    redirectToLogin()
    throw new Error('会话已失效')
  }
  const data = (await response.json().catch(() => ({}))) as { error?: string } & T
  if (!response.ok) throw new Error(data.error || `请求失败（HTTP ${response.status}）`)
  return data
}

export function UpstreamTab({ canWrite }: { canWrite: boolean }) {
  const { toast, confirm } = useFeedback()
  const [sort, setSort] = useState<SortState>({ key: 'name', dir: 'asc' })
  const [rowNotes, setRowNotes] = useState<Record<number, RowTestNote>>({})
  const [rowTesting, setRowTesting] = useState<Record<number, boolean>>({})
  const noteTimers = useRef<Record<number, number>>({})

  // 新增/编辑弹窗状态
  const [editOpen, setEditOpen] = useState(false)
  const [editing, setEditing] = useState<UpstreamTarget | null>(null)
  const [form, setForm] = useState<UpstreamForm>(emptyForm)
  const [formError, setFormError] = useState('')
  const [modalTest, setModalTest] = useState<RowTestNote | null>(null)
  const saveSub = useSubmitting()
  const testSub = useSubmitting()

  // 批量导入弹窗状态
  const [importOpen, setImportOpen] = useState(false)
  const [importFile, setImportFile] = useState<File | null>(null)
  const [importMsg, setImportMsg] = useState<{ text: string; tone: 'muted' | 'bad' } | null>(null)
  const [importPreview, setImportPreview] = useState<UpstreamImportPreview | null>(null)
  const importCommitSub = useSubmitting()
  const fileInputRef = useRef<HTMLInputElement | null>(null)

  const remote = useRemote('datasource-upstream', (signal) => getJSON<UpstreamTargetsResponse>(`${API}/targets`, { signal }))
  const rpaAdapters = useRemote('datasource-rpa-adapters', (signal) => getJSON<{ adapters?: string[] }>(`${API}/rpa-adapters`, { signal }))

  useEffect(() => {
    return () => {
      Object.values(noteTimers.current).forEach((timer) => window.clearTimeout(timer))
    }
  }, [])

  const rows = useMemo(() => {
    const list = [...(remote.data?.targets ?? [])]
    list.sort((a, b) => {
      // 标星站点恒置顶，不受列排序影响
      if (Boolean(a.star_marked) !== Boolean(b.star_marked)) return a.star_marked ? -1 : 1
      let cmp = 0
      if (sort.key === 'user_id') cmp = (a.user_id || 0) - (b.user_id || 0)
      else if (sort.key === 'site_type') cmp = (a.site_type || 'new-api').localeCompare(b.site_type || 'new-api')
      else cmp = a.name.localeCompare(b.name)
      return sort.dir === 'asc' ? cmp : -cmp
    })
    return list
  }, [remote.data, sort])

  function toggleSort(key: string) {
    setSort((cur) => (cur.key === key ? { key, dir: cur.dir === 'asc' ? 'desc' : 'asc' } : { key, dir: 'asc' }))
  }

  function openAdd() {
    setEditing(null)
    setForm(emptyForm())
    setFormError('')
    setModalTest(null)
    setEditOpen(true)
  }

  function openEdit(target: UpstreamTarget) {
    setEditing(target)
    setForm({
      id: target.id,
      name: target.name,
      alias: target.alias || '',
      base_url: '',
      sk: '',
      enabled: Boolean(target.enabled),
      user_id: target.user_id ? String(target.user_id) : '',
      site_type: target.site_type || 'new-api',
      rpa_currency: target.rpa_currency || '',
      star_marked: Boolean(target.star_marked),
      login_url_pattern: target.login_url_pattern || '',
    })
    setFormError('')
    setModalTest(null)
    setEditOpen(true)
  }

  async function toggleEnabled(target: UpstreamTarget, next: boolean) {
    try {
      // 故意不传 alias：后端指针语义下字段缺省 = 保留原别名。
      await sendJSON('PUT', `${API}/targets/${target.id}`, {
        name: target.name,
        base_url: '',
        sk: '',
        enabled: next,
        user_id: target.user_id || 0,
        site_type: target.site_type || 'new-api',
        rpa_currency: target.rpa_currency || '',
        star_marked: Boolean(target.star_marked),
      })
      remote.setData((cur) =>
        cur
          ? { ...cur, targets: (cur.targets ?? []).map((item) => (item.id === target.id ? { ...item, enabled: next } : item)) }
          : cur,
      )
      toast(`${next ? '已启用' : '已暂停'}：${target.name}`, { type: 'ok' })
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`操作失败：${msg}`, { type: 'err' })
    }
  }

  async function saveTarget() {
    setFormError('')
    const name = form.name.trim()
    const base_url = form.base_url.trim()
    if (!name) {
      setFormError('名称必填')
      return
    }
    if (!editing && !base_url) {
      setFormError('新增时 Base URL 必填')
      return
    }
    await saveSub.run(async () => {
      try {
        const payload = {
          name,
          // 别名恒发送字符串：空串即清除（后端指针语义）。
          alias: form.alias.trim(),
          base_url,
          sk: form.sk.trim(),
          enabled: form.enabled,
          user_id: Number.parseInt(form.user_id, 10) || 0,
          site_type: form.site_type,
          rpa_currency: form.site_type === 'rpa' ? form.rpa_currency : '',
          star_marked: form.star_marked,
          login_url_pattern: form.login_url_pattern.trim(),
        }
        if (editing) await sendJSON('PUT', `${API}/targets/${editing.id}`, payload)
        else await sendJSON('POST', `${API}/targets`, payload)
        setEditOpen(false)
        setEditing(null)
        toast('已保存', { type: 'ok' })
        await remote.reload()
      } catch (error) {
        const msg = describeError(error)
        if (msg) setFormError(msg)
      }
    })
  }

  async function deleteTarget(target: UpstreamTarget) {
    const ok = await confirm({
      title: '删除上游站点',
      message: `确认删除「${target.name}」？历史数据一并删除。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    try {
      await sendJSON('DELETE', `${API}/targets/${target.id}`)
      toast(`已删除：${target.name}`, { type: 'ok' })
      await remote.reload()
    } catch (error) {
      const msg = describeError(error)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    }
  }

  async function testInModal() {
    await testSub.run(async () => {
      setModalTest({ text: '测试中…', tone: 'muted' })
      try {
        const body: Record<string, unknown> = {
          base_url: form.base_url.trim(),
          sk: form.sk.trim(),
          user_id: Number.parseInt(form.user_id, 10) || 0,
          site_type: form.site_type,
          login_url_pattern: form.login_url_pattern.trim(),
        }
        if (editing) body.id = editing.id
        const data = await sendJSON<UpstreamTestResult>('POST', `${API}/test-connection`, body)
        const tip = data.used_saved_url ? `（地址留空，测试的是已保存地址 ${data.base_url || ''}）` : ''
        if (data.ok) {
          setModalTest({ text: `连接成功，余额 $${Number(data.balance || 0).toFixed(2)}${tip}`, tone: 'good' })
        } else {
          setModalTest({ text: `失败：${data.error || '未知'}${tip}`, tone: 'bad' })
        }
      } catch (error) {
        const msg = describeError(error)
        if (msg) setModalTest({ text: msg, tone: 'bad' })
      }
    })
  }

  async function testRow(target: UpstreamTarget) {
    window.clearTimeout(noteTimers.current[target.id])
    setRowTesting((prev) => ({ ...prev, [target.id]: true }))
    setRowNotes((prev) => ({ ...prev, [target.id]: { text: '测试中…', tone: 'muted' } }))
    try {
      const data = await sendJSON<UpstreamTestResult>('POST', `${API}/test-connection`, { id: target.id })
      setRowNotes((prev) => ({
        ...prev,
        [target.id]: data.ok
          ? { text: `✓ 余额 $${Number(data.balance || 0).toFixed(2)}`, tone: 'good' }
          : { text: `✗ ${data.error || '未知'}`, tone: 'bad' },
      }))
    } catch (error) {
      const msg = describeError(error)
      setRowNotes((prev) => ({ ...prev, [target.id]: { text: `✗ ${msg || '网络错误'}`, tone: 'bad' } }))
    } finally {
      setRowTesting((prev) => ({ ...prev, [target.id]: false }))
      noteTimers.current[target.id] = window.setTimeout(() => {
        setRowNotes((prev) => {
          const next = { ...prev }
          delete next[target.id]
          return next
        })
      }, 5000)
    }
  }

  function openImport() {
    setImportFile(null)
    setImportMsg(null)
    setImportPreview(null)
    if (fileInputRef.current) fileInputRef.current.value = ''
    setImportOpen(true)
  }

  async function handlePreviewFile(file: File | null) {
    setImportFile(file)
    setImportPreview(null)
    if (!file) {
      setImportMsg({ text: '请先选择文件', tone: 'bad' })
      return
    }
    setImportMsg({ text: '解析中…', tone: 'muted' })
    const fd = new FormData()
    fd.append('file', file)
    try {
      const data = await postFormData<UpstreamImportPreview>(`${API}/import/preview`, fd)
      setImportMsg(null)
      setImportPreview(data)
    } catch (error) {
      setImportMsg({ text: describeError(error) || '解析失败', tone: 'bad' })
    }
  }

  async function commitImport() {
    if (!importFile) return
    await importCommitSub.run(async () => {
      const fd = new FormData()
      fd.append('file', importFile)
      try {
        const data = await postFormData<UpstreamImportCommit>(`${API}/import/commit`, fd)
        const errs = data.errors ?? []
        let msg = `导入完成：新增 ${data.inserted || 0}，更新 ${data.updated || 0}`
        if (errs.length) msg += `，${errs.length} 行失败`
        toast(msg, { type: errs.length ? 'err' : 'ok', duration: 3500 })
        setImportOpen(false)
        await remote.reload()
      } catch (error) {
        const msg = describeError(error)
        if (msg) toast(msg, { type: 'err' })
      }
    })
  }

  const adapterOptions = useMemo(() => {
    const names = rpaAdapters.data?.adapters ?? []
    return [['', editing ? '不修改请留空' : '请选择 RPA 适配器'] as const, ...names.map((name) => [name, name] as const)]
  }, [rpaAdapters.data, editing])

  const columns: Column<UpstreamTarget>[] = [
    {
      key: 'name',
      title: '站点',
      sortable: true,
      mobile: 'primary',
      render: (row) => (
        <div>
          <div className="font-medium text-ink">
            {row.star_marked && (
              <span title="重点渠道" className="mr-1 text-amber-500">
                ★
              </span>
            )}
            {row.name}
          </div>
          {row.alias && (
            <div className="mt-0.5 text-xs text-muted" title="余额监控页与告警只显示此别名">
              别名：{row.alias}
            </div>
          )}
        </div>
      ),
    },
    {
      key: 'base_url_masked',
      title: 'Base URL',
      wrap: true,
      render: (row) => {
        const note = rowNotes[row.id]
        return (
          <div>
            <div className="font-mono text-xs text-slate-700">{row.base_url_masked || '—'}</div>
            {note && (
              <div
                className={cx(
                  'mt-0.5 text-xs',
                  note.tone === 'good' ? 'text-emerald-600' : note.tone === 'bad' ? 'text-rose-600' : 'text-muted',
                )}
              >
                {note.text}
              </div>
            )}
          </div>
        )
      },
    },
    {
      key: 'sk_masked',
      title: 'SK / 适配器',
      render: (row) => <code className="rounded bg-slate-100 px-1.5 py-0.5 text-xs">{row.sk_masked || '—'}</code>,
    },
    {
      key: 'site_type',
      title: '类型',
      sortable: true,
      mobile: 'secondary',
      render: (row) => <Badge tone="info">{row.site_type || 'new-api'}</Badge>,
    },
    {
      key: 'user_id',
      title: '用户ID',
      sortable: true,
      render: (row) => row.user_id || '—',
    },
    {
      key: 'enabled',
      title: '启用',
      mobile: 'secondary',
      render: (row) => (
        <Switch
          checked={Boolean(row.enabled)}
          disabled={!canWrite}
          onChange={(next) => void toggleEnabled(row, next)}
        />
      ),
    },
  ]

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
        <span>身份与鉴权信息登记 · 余额监控配置见「余额监控」页 · SK 只读余额权限</span>
      </div>

      <ErrorBanner message={remote.error} onRetry={() => void remote.reload()} />

      <DataTable
        title="上游站点"
        rows={rows}
        columns={columns}
        rowKey={(row) => String(row.id)}
        loading={remote.loading}
        sort={sort}
        onSort={toggleSort}
        rowClassName={(row) => (!row.enabled ? 'opacity-60' : undefined)}
        empty="暂无上游站点，点击「添加上游站点」开始"
        extra={
          <div className="flex flex-wrap items-center gap-2">
            <Btn size="sm" icon="refresh" onClick={() => void remote.reload()} disabled={remote.refreshing}>
              刷新
            </Btn>
            <Btn
              size="sm"
              icon="download"
              title="导出全部站点为 xlsx"
              onClick={() => window.location.assign(`${API}/export?fmt=xlsx`)}
            >
              导出 xlsx
            </Btn>
            <Btn size="sm" disabled={!canWrite} title={!canWrite ? READONLY_TITLE : undefined} onClick={openImport}>
              批量导入
            </Btn>
            <Btn
              size="sm"
              variant="primary"
              icon="plus"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={openAdd}
            >
              添加上游站点
            </Btn>
          </div>
        }
        actions={(row) => (
          <>
            <Btn
              size="sm"
              disabled={!canWrite || Boolean(rowTesting[row.id])}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void testRow(row)}
            >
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
              onClick={() => void deleteTarget(row)}
            >
              删除
            </Btn>
          </>
        )}
      />

      {editOpen && (
        <Modal
          title={editing ? `编辑：${editing.name}` : '添加上游站点'}
          onClose={() => setEditOpen(false)}
          mode="form"
          size="md"
          footer={
            <>
              <Btn onClick={() => setEditOpen(false)}>取消</Btn>
              <Btn disabled={!canWrite || testSub.busy} onClick={() => void testInModal()}>
                {testSub.busy ? '测试中…' : '测试连接'}
              </Btn>
              <Btn variant="primary" disabled={!canWrite || saveSub.busy} onClick={() => void saveTarget()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Input
                label="站点名称 *"
                value={form.name}
                placeholder="如：国内总站-主"
                onChange={(v) => setForm((f) => ({ ...f, name: v }))}
              />
              <Input
                label="渠道别名"
                value={form.alias}
                placeholder="如：渠道A"
                hint="设置后「余额监控」页与钉钉告警只显示别名；留空即清除别名"
                onChange={(v) => setForm((f) => ({ ...f, alias: v }))}
              />
            </div>

            <Input
              label={editing ? '站点地址 (base_url)' : '站点地址 (base_url) *'}
              value={form.base_url}
              placeholder={editing ? '不修改请留空（当前已保存）' : 'https://xxx.internal'}
              onChange={(v) => setForm((f) => ({ ...f, base_url: v }))}
            />

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Select
                label="站点类型"
                value={form.site_type}
                options={SITE_TYPE_OPTIONS}
                onChange={(v) => setForm((f) => ({ ...f, site_type: v }))}
              />
              <Input
                label="用户ID"
                type="number"
                value={form.user_id}
                placeholder="主站用户ID"
                onChange={(v) => setForm((f) => ({ ...f, user_id: v }))}
              />
            </div>

            <p className="text-xs leading-relaxed text-muted">
              仅 new-api 采集真实消耗，其余类型预留。kimi 走官方接口，只需填 SK（余额单位为人民币）；teamo 填 Base URL 与 API Key；kiro
              号池填聚合面板地址与 ADMIN_API_KEY；tinsura 万数填 https://console.tinsura.com 与 sk-prov- 管理密钥。
            </p>

            {form.site_type === 'rpa' ? (
              <div className="space-y-3 rounded-xl border border-line bg-slate-50/70 p-4">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Select
                    label={editing ? 'RPA 适配器（留空=不修改）' : 'RPA 适配器 *'}
                    value={form.sk}
                    options={adapterOptions}
                    onChange={(v) => setForm((f) => ({ ...f, sk: v }))}
                  />
                  <Select
                    label="RPA 余额币种"
                    value={form.rpa_currency}
                    options={RPA_CURRENCY_OPTIONS}
                    onChange={(v) => setForm((f) => ({ ...f, rpa_currency: v }))}
                  />
                </div>
                <Input
                  label="登录页 URL 模式（RPA 站点）"
                  value={form.login_url_pattern}
                  placeholder="https://example.com/login"
                  hint="鉴权失效时自动跳转此地址并暂停采集（仅 RPA 类型需填写）"
                  onChange={(v) => setForm((f) => ({ ...f, login_url_pattern: v }))}
                />
              </div>
            ) : (
              <Input
                label={editing ? '查余额 SK（留空=不修改）' : '查余额 SK *'}
                type="password"
                value={form.sk}
                placeholder={editing ? '不修改请留空' : 'sk-...'}
                hint="请使用只读余额权限 SK，勿用高权限 SK（AES 加密落库）"
                onChange={(v) => setForm((f) => ({ ...f, sk: v }))}
              />
            )}

            <div className="flex flex-wrap items-center gap-6">
              <Switch checked={form.enabled} label="启用采集" onChange={(v) => setForm((f) => ({ ...f, enabled: v }))} />
              <Switch checked={form.star_marked} label="标星（重点渠道置顶）" onChange={(v) => setForm((f) => ({ ...f, star_marked: v }))} />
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

      {importOpen && (
        <Modal
          title="批量导入监控目标"
          onClose={() => setImportOpen(false)}
          mode="form"
          size="lg"
          footer={
            <>
              <Btn onClick={() => setImportOpen(false)}>取消</Btn>
              <Btn
                variant="primary"
                disabled={!canWrite || !importPreview?.rows?.length || importCommitSub.busy}
                onClick={() => void commitImport()}
              >
                {importCommitSub.busy ? '导入中…' : '确认导入'}
              </Btn>
            </>
          }
        >
          <div className="space-y-5 text-sm">
            <div className="space-y-2">
              <div className="font-semibold">① 下载模板</div>
              <a
                className="inline-flex items-center gap-1.5 text-accent hover:underline"
                href={`${API}/import/template?fmt=xlsx`}
                download
              >
                下载 xlsx 模板
              </a>
              <p className="text-xs leading-relaxed text-muted">
                列：站点名称 / 渠道别名 / 接口地址 / 预警阈值 / 启用 / 用户ID / 联系方式 / 联系人 / 开票方式（唯一键为站点名称；启用列填
                TRUE/1 表示开启）。导出的 xlsx 可直接回导，多余列自动忽略。不含 SK，密钥请在编辑页维护。
                <br />
                渠道别名：表格带此列时按单元格值覆盖（留空即清除别名）；整列不存在（旧模板）则保留原别名不动。
              </p>
            </div>

            <div className="space-y-2">
              <div className="font-semibold">② 选择文件并预览</div>
              <input
                ref={fileInputRef}
                type="file"
                accept=".xlsx"
                className="block w-full text-xs text-slate-600 file:mr-3 file:rounded-lg file:border file:border-line file:bg-white file:px-3 file:py-1.5 file:text-xs file:font-medium hover:file:bg-slate-50"
                onChange={(event) => void handlePreviewFile(event.target.files?.[0] ?? null)}
              />
              {importMsg && (
                <div className={cx('text-xs', importMsg.tone === 'bad' ? 'text-rose-600' : 'text-muted')}>{importMsg.text}</div>
              )}
            </div>

            {importPreview && (
              <div className="space-y-3">
                <div className="flex flex-wrap gap-2 text-xs">
                  <Badge tone="good">新增 {importPreview.preview?.insert || 0}</Badge>
                  <Badge tone="info">更新 {importPreview.preview?.update || 0}</Badge>
                  <Badge tone={(importPreview.preview?.errors?.length || 0) > 0 ? 'bad' : 'neutral'}>
                    错误 {importPreview.preview?.errors?.length || 0}
                  </Badge>
                </div>

                {(importPreview.preview?.errors?.length ?? 0) > 0 && (
                  <div className="rounded-lg border border-rose-200 bg-rose-50 p-3 text-xs text-rose-700 space-y-1">
                    {importPreview.preview?.errors?.map((err, idx) => (
                      <div key={idx}>{err}</div>
                    ))}
                  </div>
                )}

                <div className="max-h-64 overflow-auto rounded-lg border border-line">
                  <table>
                    <thead>
                      <tr>
                        <th>动作</th>
                        <th>名称</th>
                        <th>别名</th>
                        <th>Base URL</th>
                        <th>用户ID</th>
                        <th>阈值</th>
                        <th>监控</th>
                      </tr>
                    </thead>
                    <tbody>
                      {(importPreview.rows ?? []).map((row, idx) => (
                        <tr key={`${row.name}-${idx}`}>
                          <td>
                            <Badge tone={row.action === 'update' ? 'info' : 'good'}>
                              {row.action === 'update' ? '更新' : '新增'}
                            </Badge>
                          </td>
                          <td>{row.name}</td>
                          <td>
                            {row.alias == null ? (
                              <span className="text-muted">不变</span>
                            ) : row.alias === '' ? (
                              <span className="text-amber-700">清除</span>
                            ) : (
                              row.alias
                            )}
                          </td>
                          <td className="font-mono text-xs">{row.base_url}</td>
                          <td>{row.user_id || ''}</td>
                          <td>${Number(row.threshold || 0).toFixed(2)}</td>
                          <td>{row.enabled ? '启用' : '停用'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                <p className="text-xs text-muted">
                  导入不涉及 SK：更新已有站点保留原 SK/类型/币种不变；新增站点需到编辑页补录 SK（RPA 站点还需补选适配器）后才能采集余额。
                </p>
              </div>
            )}
          </div>
        </Modal>
      )}
    </div>
  )
}
