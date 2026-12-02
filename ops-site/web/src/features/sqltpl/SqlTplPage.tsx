import { useEffect, useMemo, useRef, useState } from 'react'
import { useCanWrite } from '../../app/context'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Drawer, Modal } from '../../components/Overlay'
import {
  Badge,
  Btn,
  Empty,
  ErrorBanner,
  Field,
  FilterBar,
  Input,
  PageHeader,
  Panel,
  Segmented,
  Select,
  Skeleton,
  Switch,
  Textarea,
  type SelectOption,
} from '../../components/ui'
import { getJSON, sendJSON, withQuery } from '../../lib/api'
import { thousands } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import {
  READONLY_TITLE,
  SQLTPL_NAV_ID,
  extractSingleTemplate,
  extractTemplates,
  formatCell,
  formatTemplateTime,
  formatUpstreamError,
  renderSqlWithParams,
  roleLabel,
  rowsToObjects,
  rowsToTsv,
  templateCategory,
  unwrapErrorMessage,
  type SqlParamSpec,
  type SqlQueryResponse,
  type SqlQueryResult,
  type SqlTemplate,
  type SqlTemplateUpsertPayload,
  type StationsResponse,
} from './types'

const API = '/f/sqltpl/api'

const DB_OP_FILTER_OPTIONS: ReadonlyArray<SelectOption> = [
  ['', '全部类型'],
  ['query', 'query（查询）'],
  ['exec', 'exec（写入）'],
]

const STATUS_FILTER_OPTIONS: ReadonlyArray<SelectOption> = [
  ['', '全部状态'],
  ['enabled', '已启用'],
  ['disabled', '已停用'],
]

const DB_OP_FORM_OPTIONS: ReadonlyArray<SelectOption> = [
  ['query', 'query（只读查询）'],
  ['exec', 'exec（受控写入）'],
]

type TemplateForm = {
  name: string
  db_op: 'query' | 'exec'
  sql_text: string
  description: string
  min_role: string
  max_rows: string
  timeout_ms: string
  allowed_ips: string
  params_json: string
  enabled: boolean
}

function emptyTemplateForm(): TemplateForm {
  return {
    name: '',
    db_op: 'query',
    sql_text: '',
    description: '',
    min_role: '10',
    max_rows: '1000',
    timeout_ms: '5000',
    allowed_ips: '',
    params_json: '[]',
    enabled: true,
  }
}

function templateToForm(tpl: SqlTemplate): TemplateForm {
  return {
    name: tpl.name,
    db_op: tpl.db_op === 'exec' ? 'exec' : 'query',
    sql_text: tpl.sql_text,
    description: tpl.description,
    min_role: String(tpl.min_role || 10),
    max_rows: String(tpl.max_rows || 1000),
    timeout_ms: String(tpl.timeout_ms || 5000),
    allowed_ips: tpl.allowed_ips.join('\n'),
    params_json: tpl.params_schema_raw || '[]',
    enabled: tpl.enabled,
  }
}

export function SqlTplPage() {
  const canWrite = useCanWrite(SQLTPL_NAV_ID)
  const { toast, confirm } = useFeedback()
  const consoleRef = useRef<HTMLDivElement | null>(null)

  // 运营站点列表
  const [stationChoice, setStationChoice] = useState('')
  const stationsRemote = useRemote('sqltpl:stations', (signal) =>
    getJSON<StationsResponse>('/api/stations', { signal }).then((res) => res.stations ?? []),
  )
  const stationList = stationsRemote.data ?? []
  const stationReady = stationsRemote.data !== undefined || Boolean(stationsRemote.error)
  const stationOptions: SelectOption[] = stationList.length
    ? stationList.map((s): SelectOption => [s.id, s.name || s.id])
    : [['', '默认站点']]
  const station = stationList.some((s) => s.id === stationChoice) ? stationChoice : (stationList[0]?.id ?? '')

  // 模板列表（按站点隔离，响应顶栏刷新）
  const listURL = withQuery(`${API}/list`, { station })
  const templatesRemote = useRemote(
    listURL,
    (signal) => getJSON<unknown>(listURL, { signal }).then(extractTemplates),
    { enabled: stationReady, scope: station },
  )
  const templates = templatesRemote.data ?? []

  // 只读 SQL 控制台状态
  const [sqlInput, setSqlInput] = useState('')
  const [maxRowsInput, setMaxRowsInput] = useState('100')
  const [queryResult, setQueryResult] = useState<SqlQueryResult | null>(null)
  const [queryError, setQueryError] = useState('')
  const [resultView, setResultView] = useState<'table' | 'json'>('table')
  const querySub = useSubmitting()

  // 模板筛选状态
  const [keyword, setKeyword] = useState('')
  const [categoryFilter, setCategoryFilter] = useState('')
  const [opFilter, setOpFilter] = useState('')
  const [statusFilter, setStatusFilter] = useState('')

  // 模板详情抽屉状态
  const [detailName, setDetailName] = useState<string | null>(null)
  const [detailTab, setDetailTab] = useState<'detail' | 'json'>('detail')
  const [paramValues, setParamValues] = useState<Record<string, string>>({})

  // 新建 / 编辑模板弹窗状态
  const [modalOpen, setModalOpen] = useState(false)
  const [editingName, setEditingName] = useState<string | null>(null)
  const [form, setForm] = useState<TemplateForm>(emptyTemplateForm)
  const [formError, setFormError] = useState('')
  const saveSub = useSubmitting()

  // 行内异步操作态
  const [togglingNames, setTogglingNames] = useState<Record<string, boolean>>({})
  const [deletingNames, setDeletingNames] = useState<Record<string, boolean>>({})
  const editLoadSeq = useRef(0)

  // 切换站点时清理控制台查询结果与详情抽屉，避免跨站残留旧数据。
  useEffect(() => {
    setQueryResult(null)
    setQueryError('')
    setDetailName(null)
  }, [station])

  const detailURL = detailName ? withQuery(`${API}/get`, { station, name: detailName }) : ''
  const detailRemote = useRemote(
    detailURL || 'sqltpl:detail:idle',
    (signal) => getJSON<unknown>(detailURL, { signal }).then(extractSingleTemplate),
    { enabled: Boolean(detailName) && stationReady, scope: station },
  )

  // 详情模板加载完成后按参数默认值初始化填写框。
  useEffect(() => {
    const tpl = detailRemote.data?.template
    if (!tpl) return
    const next: Record<string, string> = {}
    for (const p of tpl.params) {
      if (!p.name) continue
      next[p.name] = p.default !== undefined && p.default !== null ? String(p.default) : ''
    }
    setParamValues(next)
  }, [detailRemote.data?.template])

  const categoryOptions = useMemo<SelectOption[]>(() => {
    const set = new Set<string>()
    for (const tpl of templates) set.add(templateCategory(tpl.name))
    const sorted = Array.from(set).sort((a, b) => a.localeCompare(b))
    return [['', '全部分类'], ...sorted.map((cat): SelectOption => [cat, cat])]
  }, [templates])

  const filteredTemplates = useMemo(() => {
    const q = keyword.trim().toLowerCase()
    return templates.filter((tpl) => {
      if (categoryFilter && templateCategory(tpl.name) !== categoryFilter) return false
      if (opFilter && tpl.db_op !== opFilter) return false
      if (statusFilter === 'enabled' && !tpl.enabled) return false
      if (statusFilter === 'disabled' && tpl.enabled) return false
      if (q) {
        const hit =
          tpl.name.toLowerCase().includes(q) ||
          tpl.description.toLowerCase().includes(q) ||
          tpl.sql_text.toLowerCase().includes(q)
        if (!hit) return false
      }
      return true
    })
  }, [templates, keyword, categoryFilter, opFilter, statusFilter])

  const hasFilters = Boolean(keyword.trim() || categoryFilter || opFilter || statusFilter)

  function clearFilters() {
    setKeyword('')
    setCategoryFilter('')
    setOpFilter('')
    setStatusFilter('')
  }

  async function copyText(text: string, label: string) {
    try {
      await navigator.clipboard.writeText(text)
      toast(`已复制${label}`, { type: 'ok' })
    } catch {
      toast('复制失败，请手动复制', { type: 'err' })
    }
  }

  async function runQuery(overrideSql?: string, overrideMaxRows?: number) {
    const sql = (overrideSql ?? sqlInput).trim()
    if (!sql) {
      setQueryError('请输入 SQL 查询语句')
      return
    }
    setQueryError('')
    const parsedMax = overrideMaxRows ?? (Number.parseInt(maxRowsInput, 10) || 100)
    const maxRows = Math.max(1, parsedMax)
    const started = performance.now()
    await querySub.run(async () => {
      try {
        const res = await sendJSON<SqlQueryResponse>('POST', `${API}/query`, {
          sql,
          station,
          max_rows: maxRows,
        })
        const columns = res?.columns ?? []
        const rows = res?.rows ?? []
        const rowCount = res?.row_count ?? rows.length
        setQueryResult({
          columns,
          rows,
          row_count: rowCount,
          elapsed_ms: Math.max(0, Math.round(performance.now() - started)),
        })
      } catch (err) {
        setQueryResult(null)
        const msg = formatUpstreamError(err)
        if (msg) setQueryError(msg)
      }
    })
  }

  function openDetail(name: string) {
    setDetailTab('detail')
    setDetailName(name)
  }

  function openCreateModal() {
    setEditingName(null)
    setForm(emptyTemplateForm())
    setFormError('')
    setModalOpen(true)
  }

  async function openEditModal(tpl: SqlTemplate) {
    editLoadSeq.current += 1
    const seq = editLoadSeq.current
    setEditingName(tpl.name)
    setForm(templateToForm(tpl))
    setFormError('')
    setModalOpen(true)
    // 列表接口若精简了字段，再拉一次详情补齐最新内容。
    if (!tpl.sql_text) {
      try {
        const res = await getJSON<unknown>(withQuery(`${API}/get`, { station, name: tpl.name }))
        if (editLoadSeq.current !== seq) return
        const { template } = extractSingleTemplate(res)
        if (template.name) setForm(templateToForm(template))
      } catch (err) {
        if (editLoadSeq.current !== seq) return
        const msg = formatUpstreamError(err)
        if (msg) setFormError(`加载完整模板失败：${msg}`)
      }
    }
  }

  function closeModal() {
    editLoadSeq.current += 1
    setModalOpen(false)
    setEditingName(null)
    setFormError('')
  }

  async function saveTemplate() {
    setFormError('')
    const name = form.name.trim()
    const sqlText = form.sql_text.trim()
    if (!name) {
      setFormError('模板名称必填')
      return
    }
    if (!sqlText) {
      setFormError('SQL 语句必填')
      return
    }

    let params: SqlParamSpec[] = []
    if (form.params_json.trim()) {
      try {
        const parsed: unknown = JSON.parse(form.params_json)
        if (!Array.isArray(parsed)) {
          setFormError('参数声明必须是 JSON 数组，例如 [] 或 [{"name":"n","type":"int"}]')
          return
        }
        params = parsed as SqlParamSpec[]
      } catch (err) {
        setFormError(`参数声明 JSON 解析失败：${err instanceof Error ? err.message : String(err)}`)
        return
      }
    }

    const allowedIps = form.allowed_ips
      .split(/[\n,]+/)
      .map((item) => item.trim())
      .filter(Boolean)

    const payload: SqlTemplateUpsertPayload = {
      name,
      db_op: form.db_op,
      sql_text: sqlText,
      params,
      description: form.description.trim(),
      min_role: Number.parseInt(form.min_role, 10) || 10,
      allowed_ips: allowedIps,
      enabled: form.enabled,
      max_rows: Number.parseInt(form.max_rows, 10) || 1000,
      timeout_ms: Number.parseInt(form.timeout_ms, 10) || 5000,
    }

    await saveSub.run(async () => {
      try {
        if (editingName) {
          await sendJSON('PUT', withQuery(`${API}/update`, { station, name: editingName }), payload)
        } else {
          await sendJSON('POST', withQuery(`${API}/create`, { station }), payload)
        }
        closeModal()
        toast(editingName ? `已更新模板：${editingName}` : `已创建模板：${name}`, { type: 'ok' })
        await templatesRemote.reload()
        if (detailName === name) void detailRemote.reload()
      } catch (err) {
        const msg = formatUpstreamError(err)
        if (msg) setFormError(`保存失败：${msg}`)
      }
    })
  }

  async function toggleTemplate(tpl: SqlTemplate) {
    if (togglingNames[tpl.name]) return
    const ok = await confirm({
      title: '切换状态',
      message: `确认切换模板 ${tpl.name} 的启停状态？`,
      confirmText: '切换',
      danger: false,
    })
    if (!ok) return
    setTogglingNames((state) => ({ ...state, [tpl.name]: true }))
    try {
      await sendJSON('PATCH', withQuery(`${API}/toggle`, { station, name: tpl.name }), { enabled: !tpl.enabled })
      toast('已切换', { type: 'ok' })
      await templatesRemote.reload()
      if (detailName === tpl.name) void detailRemote.reload()
    } catch (err) {
      const msg = formatUpstreamError(err)
      if (msg) toast(`操作失败：${msg}`, { type: 'err' })
    } finally {
      setTogglingNames((state) => {
        const next = { ...state }
        delete next[tpl.name]
        return next
      })
    }
  }

  async function deleteTemplate(tpl: SqlTemplate) {
    if (deletingNames[tpl.name]) return
    const ok = await confirm({
      title: '删除 SQL 模板',
      message: `确认删除模板「${tpl.name}」？删除后依赖该模板的调用将立即失效，操作不可撤销。`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    setDeletingNames((state) => ({ ...state, [tpl.name]: true }))
    try {
      await sendJSON('DELETE', withQuery(`${API}/delete`, { station, name: tpl.name }))
      if (detailName === tpl.name) setDetailName(null)
      toast(`已删除模板：${tpl.name}`, { type: 'ok' })
      await templatesRemote.reload()
    } catch (err) {
      const msg = formatUpstreamError(err)
      if (msg) toast(`删除失败：${msg}`, { type: 'err' })
    } finally {
      setDeletingNames((state) => {
        const next = { ...state }
        delete next[tpl.name]
        return next
      })
    }
  }

  function fillConsoleFromDetail(tpl: SqlTemplate, executeNow: boolean) {
    const rendered = renderSqlWithParams(tpl.sql_text, tpl.params, paramValues)
    const maxRows = tpl.max_rows > 0 ? Math.min(tpl.max_rows, 1000) : 100
    setSqlInput(rendered)
    setMaxRowsInput(String(maxRows))
    setDetailName(null)
    consoleRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' })
    if (executeNow && canWrite) {
      void runQuery(rendered, maxRows)
    } else {
      toast('已填入只读 SQL 控制台', { type: 'ok' })
    }
  }

  const columns: Column<SqlTemplate>[] = [
    {
      key: 'name',
      title: '名称',
      mobile: 'primary',
      render: (tpl) => (
        <div className="min-w-0">
          <button
            type="button"
            onClick={() => openDetail(tpl.name)}
            className="text-left font-mono text-xs font-medium text-ink hover:text-accent hover:underline"
          >
            {tpl.name}
          </button>
          {tpl.description && (
            <div className="mt-0.5 max-w-[360px] truncate text-xs text-muted" title={tpl.description}>
              {tpl.description}
            </div>
          )}
        </div>
      ),
    },
    {
      key: 'category',
      title: '分类',
      mobile: 'secondary',
      render: (tpl) => <Badge tone="neutral">{templateCategory(tpl.name)}</Badge>,
    },
    {
      key: 'db_op',
      title: '类型',
      mobile: 'secondary',
      render: (tpl) => (
        <Badge tone={tpl.db_op === 'exec' ? 'warn' : 'info'}>{tpl.db_op || '—'}</Badge>
      ),
    },
    {
      key: 'min_role',
      title: '角色',
      mobile: 'fold',
      render: (tpl) => <span className="num text-xs text-muted">{roleLabel(tpl.min_role)}</span>,
    },
    {
      key: 'limits',
      title: '上限 / 超时',
      mobile: 'fold',
      render: (tpl) => (
        <span className="num text-xs text-muted">
          {tpl.max_rows ? `${thousands(tpl.max_rows)} 行` : '—'} · {tpl.timeout_ms ? `${thousands(tpl.timeout_ms)} ms` : '—'}
        </span>
      ),
    },
    {
      key: 'enabled',
      title: '状态',
      mobile: 'secondary',
      render: (tpl) => (tpl.enabled ? <Badge tone="good">启用</Badge> : <Badge tone="neutral">停用</Badge>),
    },
  ]

  const detailTemplate = detailRemote.data?.template
  const detailPreviewSql = useMemo(() => {
    if (!detailTemplate) return ''
    return renderSqlWithParams(detailTemplate.sql_text, detailTemplate.params, paramValues)
  }, [detailTemplate, paramValues])

  const resultJsonText = useMemo(() => {
    if (!queryResult) return ''
    return JSON.stringify(rowsToObjects(queryResult.columns, queryResult.rows), null, 2)
  }, [queryResult])

  return (
    <div className="space-y-4">
      <PageHeader
        title="SQL 模板"
        description="浏览/管理主站预置 SQL 模板（query / exec）· 只读 SQL 控制台"
        extra={
          <>
            <Select
              ariaLabel="选择运营站点"
              value={station}
              options={stationOptions}
              onChange={setStationChoice}
              className="w-44"
            />
            <Btn
              size="sm"
              icon="refresh"
              disabled={templatesRemote.refreshing || stationsRemote.refreshing}
              onClick={() => void templatesRemote.reload()}
            >
              刷新
            </Btn>
            <Btn
              size="sm"
              variant="primary"
              icon="plus"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={openCreateModal}
            >
              新建模板
            </Btn>
          </>
        }
      />

      <ErrorBanner
        message={stationsRemote.error ? `站点列表加载失败：${stationsRemote.error}` : ''}
        onRetry={() => void stationsRemote.reload()}
      />

      {/* 只读 SQL 控制台 */}
      <div ref={consoleRef}>
        <Panel
          title="只读 SQL 控制台"
          extra={
            <span className="text-xs text-muted">
              仅允许单条 SELECT / WITH 查询，受主站护栏与开关约束
            </span>
          }
          bodyClassName="space-y-3 p-5"
        >
          <Field label="SQL 查询（快捷键 Ctrl / ⌘ + Enter 执行）">
            <textarea
              rows={4}
              value={sqlInput}
              onChange={(event) => setSqlInput(event.target.value)}
              onKeyDown={(event) => {
                if ((event.metaKey || event.ctrlKey) && event.key === 'Enter' && canWrite && !querySub.busy) {
                  event.preventDefault()
                  void runQuery()
                }
              }}
              placeholder="SELECT id, username FROM users LIMIT 20"
              className="w-full resize-y rounded-lg border border-line bg-white px-3 py-2.5 font-mono text-xs leading-relaxed text-ink"
            />
          </Field>

          <div className="flex flex-wrap items-center gap-3">
            <div className="flex items-center gap-2">
              <span className="text-xs font-medium text-muted">最大行数</span>
              <input
                type="number"
                min={1}
                value={maxRowsInput}
                onChange={(event) => setMaxRowsInput(event.target.value)}
                aria-label="最大行数"
                className="w-24 rounded-lg border border-line bg-white px-2.5 py-1.5 text-sm"
              />
            </div>
            <Btn
              size="sm"
              variant="primary"
              icon="code"
              disabled={!canWrite || querySub.busy}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void runQuery()}
            >
              {querySub.busy ? '执行中…' : '执行查询'}
            </Btn>
            {(sqlInput || queryResult || queryError) && (
              <Btn
                size="sm"
                variant="ghost"
                disabled={querySub.busy}
                onClick={() => {
                  setSqlInput('')
                  setQueryResult(null)
                  setQueryError('')
                }}
              >
                清空
              </Btn>
            )}
            {queryResult && (
              <span className="num text-xs text-muted">
                返回 {thousands(queryResult.row_count)} 行 · {queryResult.elapsed_ms} ms
              </span>
            )}
          </div>

          <ErrorBanner message={queryError} onClose={() => setQueryError('')} />

          {queryResult && (
            <div className="space-y-3 border-t border-line pt-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Segmented<'table' | 'json'>
                  ariaLabel="查询结果展示方式"
                  value={resultView}
                  options={[
                    ['table', '表格'],
                    ['json', 'JSON'],
                  ]}
                  onChange={setResultView}
                />
                <div className="flex flex-wrap gap-2">
                  <Btn
                    size="sm"
                    icon="copy"
                    onClick={() => void copyText(resultJsonText, ' JSON 结果')}
                  >
                    复制 JSON
                  </Btn>
                  <Btn
                    size="sm"
                    icon="copy"
                    onClick={() => void copyText(rowsToTsv(queryResult.columns, queryResult.rows), '表格（TSV）')}
                  >
                    复制表格
                  </Btn>
                </div>
              </div>

              {queryResult.rows.length === 0 ? (
                <Empty text="查询成功，无返回行" icon="code" />
              ) : resultView === 'table' ? (
                <div className="scrollbar max-h-[420px] overflow-auto rounded-lg border border-line">
                  <table>
                    <thead>
                      <tr>
                        {queryResult.columns.map((col, idx) => (
                          <th key={`${col}-${idx}`} className="sticky top-0 z-10 font-mono">
                            {col}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {queryResult.rows.map((row, rIdx) => (
                        <tr key={rIdx}>
                          {row.map((cell, cIdx) => (
                            <td key={cIdx} className="max-w-[360px] truncate font-mono text-xs" title={formatCell(cell)}>
                              {cell === null || cell === undefined ? (
                                <span className="italic text-muted">NULL</span>
                              ) : (
                                formatCell(cell)
                              )}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : (
                <pre className="scrollbar max-h-[420px] overflow-auto rounded-lg border border-line bg-slate-50 p-3 font-mono text-xs leading-relaxed text-ink">
                  {resultJsonText}
                </pre>
              )}
            </div>
          )}
        </Panel>
      </div>

      {/* 模板筛选与列表 */}
      <FilterBar
        actions={
          hasFilters ? (
            <Btn size="sm" onClick={clearFilters}>
              重置筛选
            </Btn>
          ) : undefined
        }
      >
        <Input
          label="搜索模板"
          placeholder="名称 / 说明 / SQL 关键字"
          value={keyword}
          onChange={setKeyword}
          className="sm:col-span-2"
        />
        <Select
          label="分类"
          value={categoryFilter}
          options={categoryOptions}
          onChange={setCategoryFilter}
        />
        <Select
          label="操作类型"
          value={opFilter}
          options={DB_OP_FILTER_OPTIONS}
          onChange={setOpFilter}
        />
        <Select
          label="状态"
          value={statusFilter}
          options={STATUS_FILTER_OPTIONS}
          onChange={setStatusFilter}
        />
      </FilterBar>

      <ErrorBanner
        message={unwrapErrorMessage(templatesRemote.error)}
        onRetry={() => void templatesRemote.reload()}
      />

      <DataTable
        title="SQL 模板"
        rows={filteredTemplates}
        columns={columns}
        rowKey={(tpl, index) => tpl.name || String(index)}
        loading={templatesRemote.loading}
        empty={hasFilters ? '当前筛选条件下无匹配模板' : '暂无模板'}
        extra={
          hasFilters && templates.length > 0 ? (
            <span className="text-xs text-muted">
              筛选显示 {filteredTemplates.length} / {templates.length} 条
            </span>
          ) : undefined
        }
        actions={(tpl) => (
          <>
            <Btn size="sm" onClick={() => openDetail(tpl.name)}>
              详情
            </Btn>
            <Btn
              size="sm"
              disabled={!canWrite || Boolean(togglingNames[tpl.name])}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void toggleTemplate(tpl)}
            >
              {togglingNames[tpl.name] ? '切换中…' : tpl.enabled ? '停用' : '启用'}
            </Btn>
            <Btn
              size="sm"
              disabled={!canWrite}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void openEditModal(tpl)}
            >
              编辑
            </Btn>
            <Btn
              size="sm"
              variant="danger"
              disabled={!canWrite || Boolean(deletingNames[tpl.name])}
              title={!canWrite ? READONLY_TITLE : undefined}
              onClick={() => void deleteTemplate(tpl)}
            >
              {deletingNames[tpl.name] ? '删除中…' : '删除'}
            </Btn>
          </>
        )}
      />

      {/* 模板详情与参数试跑抽屉 */}
      {detailName && (
        <Drawer
          title={detailName}
          subtitle={detailTemplate?.description || `站点：${station || '默认站'}`}
          onClose={() => setDetailName(null)}
          width="max-w-3xl"
        >
          <div className="space-y-4">
            <ErrorBanner
              message={unwrapErrorMessage(detailRemote.error)}
              onRetry={() => void detailRemote.reload()}
            />

            {detailRemote.loading && !detailTemplate ? (
              <Skeleton rows={6} />
            ) : detailTemplate ? (
              <>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Segmented<'detail' | 'json'>
                    ariaLabel="模板详情视图"
                    value={detailTab}
                    options={[
                      ['detail', '结构化详情'],
                      ['json', '原始 JSON'],
                    ]}
                    onChange={setDetailTab}
                  />
                  <div className="flex flex-wrap gap-2">
                    <Btn
                      size="sm"
                      icon="copy"
                      onClick={() => void copyText(detailTemplate.sql_text, ' SQL')}
                    >
                      复制 SQL
                    </Btn>
                    {canWrite && (
                      <Btn
                        size="sm"
                        icon="edit"
                        onClick={() => {
                          const target = detailTemplate
                          setDetailName(null)
                          void openEditModal(target)
                        }}
                      >
                        编辑模板
                      </Btn>
                    )}
                  </div>
                </div>

                {detailTab === 'detail' ? (
                  <div className="space-y-5">
                    <dl className="grid grid-cols-2 gap-3 rounded-xl border border-line bg-slate-50/70 p-4 text-sm sm:grid-cols-3">
                      <div>
                        <dt className="text-xs text-muted">操作类型</dt>
                        <dd className="mt-1">
                          <Badge tone={detailTemplate.db_op === 'exec' ? 'warn' : 'info'}>
                            {detailTemplate.db_op || '—'}
                          </Badge>
                        </dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted">状态</dt>
                        <dd className="mt-1">
                          {detailTemplate.enabled ? <Badge tone="good">启用</Badge> : <Badge tone="neutral">停用</Badge>}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted">最小角色</dt>
                        <dd className="num mt-1 font-medium text-ink">{roleLabel(detailTemplate.min_role)}</dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted">最大行数</dt>
                        <dd className="num mt-1 text-ink">
                          {detailTemplate.max_rows ? thousands(detailTemplate.max_rows) : '—'}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted">超时</dt>
                        <dd className="num mt-1 text-ink">
                          {detailTemplate.timeout_ms ? `${thousands(detailTemplate.timeout_ms)} ms` : '—'}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted">最后更新</dt>
                        <dd className="num mt-1 text-xs text-ink">{formatTemplateTime(detailTemplate.updated_at)}</dd>
                      </div>
                      <div className="col-span-2 sm:col-span-3">
                        <dt className="text-xs text-muted">允许 IP</dt>
                        <dd className="mt-1 font-mono text-xs text-ink">
                          {detailTemplate.allowed_ips.length ? detailTemplate.allowed_ips.join(', ') : '不限（继承全局白名单）'}
                        </dd>
                      </div>
                    </dl>

                    <section className="space-y-2">
                      <h4 className="text-sm font-semibold text-ink">SQL 模板原文</h4>
                      <pre className="scrollbar max-h-64 overflow-auto rounded-lg border border-line bg-slate-50 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap text-ink">
                        {detailTemplate.sql_text || '—'}
                      </pre>
                    </section>

                    <section className="space-y-3">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <h4 className="text-sm font-semibold text-ink">
                          参数声明（{detailTemplate.params.length}）
                        </h4>
                        {detailTemplate.db_op === 'query' && (
                          <div className="flex flex-wrap gap-2">
                            <Btn size="sm" onClick={() => fillConsoleFromDetail(detailTemplate, false)}>
                              填入控制台
                            </Btn>
                            <Btn
                              size="sm"
                              variant="primary"
                              icon="code"
                              disabled={!canWrite}
                              title={!canWrite ? READONLY_TITLE : undefined}
                              onClick={() => fillConsoleFromDetail(detailTemplate, true)}
                            >
                              代入并试跑
                            </Btn>
                          </div>
                        )}
                      </div>

                      {detailTemplate.params.length === 0 ? (
                        <div className="rounded-lg border border-line bg-slate-50 px-3 py-2.5 text-xs text-muted">
                          该模板未声明参数。
                        </div>
                      ) : (
                        <div className="space-y-3">
                          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                            {detailTemplate.params.map((spec) => (
                              <Input
                                key={spec.name}
                                label={
                                  <span className="inline-flex items-center gap-1.5">
                                    <code className="font-mono text-ink">@{spec.name}</code>
                                    <span className="text-[11px] text-muted">({spec.type || 'string'})</span>
                                    {spec.required && <span className="text-rose-600">*</span>}
                                  </span>
                                }
                                value={paramValues[spec.name] ?? ''}
                                placeholder={
                                  spec.default !== undefined && spec.default !== null
                                    ? `默认：${String(spec.default)}`
                                    : `输入 ${spec.type || 'string'} 值`
                                }
                                hint={
                                  [
                                    spec.min !== undefined ? `最小 ${spec.min}` : '',
                                    spec.max !== undefined ? `最大 ${spec.max}` : '',
                                    spec.max_length !== undefined ? `最长 ${spec.max_length}` : '',
                                  ]
                                    .filter(Boolean)
                                    .join(' · ') || undefined
                                }
                                disabled={detailTemplate.db_op !== 'query'}
                                onChange={(val) => setParamValues((prev) => ({ ...prev, [spec.name]: val }))}
                              />
                            ))}
                          </div>

                          {detailTemplate.db_op === 'query' && (
                            <div className="space-y-1.5">
                              <div className="flex items-center justify-between">
                                <span className="text-xs font-medium text-muted">代入后 SQL 预览</span>
                                <Btn
                                  size="sm"
                                  icon="copy"
                                  onClick={() => void copyText(detailPreviewSql, '代入后 SQL')}
                                >
                                  复制
                                </Btn>
                              </div>
                              <pre className="scrollbar max-h-48 overflow-auto rounded-lg border border-line bg-slate-50 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap text-ink">
                                {detailPreviewSql}
                              </pre>
                            </div>
                          )}
                        </div>
                      )}
                    </section>
                  </div>
                ) : (
                  <div className="space-y-2">
                    <div className="flex justify-end">
                      <Btn
                        size="sm"
                        icon="copy"
                        onClick={() =>
                          void copyText(JSON.stringify(detailRemote.data?.raw ?? {}, null, 2), '模板 JSON')
                        }
                      >
                        复制 JSON
                      </Btn>
                    </div>
                    <pre className="scrollbar max-h-[65vh] overflow-auto rounded-lg border border-line bg-slate-50 p-3 font-mono text-xs leading-relaxed text-ink">
                      {JSON.stringify(detailRemote.data?.raw ?? {}, null, 2)}
                    </pre>
                  </div>
                )}
              </>
            ) : null}
          </div>
        </Drawer>
      )}

      {/* 新建 / 编辑模板表单弹窗（mode="form"，遮罩与 ESC 均不关闭） */}
      {modalOpen && (
        <Modal
          title={editingName ? `编辑 SQL 模板：${editingName}` : '新建 SQL 模板'}
          onClose={closeModal}
          mode="form"
          size="lg"
          footer={
            <>
              <Btn onClick={closeModal}>取消</Btn>
              <Btn variant="primary" disabled={!canWrite || saveSub.busy} onClick={() => void saveTemplate()}>
                {saveSub.busy ? '保存中…' : '保存'}
              </Btn>
            </>
          }
        >
          <div className="space-y-4">
            <ErrorBanner message={formError} onClose={() => setFormError('')} />
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Input
                label="模板名称 *"
                value={form.name}
                disabled={Boolean(editingName)}
                placeholder="例如：report.consume_by_user_top_n"
                onChange={(v) => setForm((f) => ({ ...f, name: v }))}
              />
              <Select
                label="操作类型 *"
                value={form.db_op}
                options={DB_OP_FORM_OPTIONS}
                onChange={(v) => setForm((f) => ({ ...f, db_op: v === 'exec' ? 'exec' : 'query' }))}
              />
            </div>

            <Field label="SQL 语句 *">
              <textarea
                rows={6}
                value={form.sql_text}
                onChange={(event) => setForm((f) => ({ ...f, sql_text: event.target.value }))}
                placeholder="SELECT id, username FROM users WHERE created_at >= @cutoff_ms LIMIT @n"
                className="w-full resize-y rounded-lg border border-line bg-white px-3 py-2.5 font-mono text-xs leading-relaxed text-ink"
              />
            </Field>

            <Input
              label="说明"
              value={form.description}
              placeholder="简述模板用途与参数含义"
              onChange={(v) => setForm((f) => ({ ...f, description: v }))}
            />

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Input
                label="最小角色"
                type="number"
                value={form.min_role}
                onChange={(v) => setForm((f) => ({ ...f, min_role: v }))}
              />
              <Input
                label="最大行数"
                type="number"
                min={1}
                value={form.max_rows}
                onChange={(v) => setForm((f) => ({ ...f, max_rows: v }))}
              />
              <Input
                label="超时 (ms)"
                type="number"
                min={100}
                value={form.timeout_ms}
                onChange={(v) => setForm((f) => ({ ...f, timeout_ms: v }))}
              />
            </div>

            <Textarea
              label="允许 IP（每行一个或逗号分隔，留空不限）"
              rows={2}
              value={form.allowed_ips}
              placeholder="127.0.0.1"
              onChange={(v) => setForm((f) => ({ ...f, allowed_ips: v }))}
            />

            <Field
              label="参数声明（JSON 数组）"
              hint='示例：[{"name":"n","type":"int","required":false,"default":20,"min":1,"max":1000}]'
            >
              <textarea
                rows={4}
                value={form.params_json}
                onChange={(event) => setForm((f) => ({ ...f, params_json: event.target.value }))}
                className="w-full resize-y rounded-lg border border-line bg-white px-3 py-2.5 font-mono text-xs leading-relaxed text-ink"
              />
            </Field>

            <Switch
              checked={form.enabled}
              label="启用该模板"
              onChange={(v) => setForm((f) => ({ ...f, enabled: v }))}
            />
          </div>
        </Modal>
      )}
    </div>
  )
}
