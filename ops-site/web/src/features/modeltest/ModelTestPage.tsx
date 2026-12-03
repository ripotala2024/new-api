import { useEffect, useMemo, useRef, useState } from 'react'
import { useCanWrite } from '../../app/context'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { Badge, Btn, ErrorBanner, Field, Input, PageHeader, Panel, Select, Skeleton, cx, type SelectOption } from '../../components/ui'
import { ApiError, SessionExpiredError, describeError, getJSON, isAbort, redirectToLogin, sendJSON, withQuery } from '../../lib/api'
import { useRemote } from '../../lib/useRemote'
import { ResultPanel } from './ResultPanel'
import { TemplateModal, type TemplateModalDraft } from './TemplateModal'
import {
  MODE_OPTIONS,
  MODELTEST_API,
  MODELTEST_NAV_ID,
  PROTOCOLS_BY_MODE,
  READONLY_TITLE,
  categoryColor,
  mergeTemplates,
  resolveProtocol,
  type CatalogModel,
  type CatalogResponse,
  type PromptsResponse,
  type RunRecord,
  type RunRequest,
  type RunResponse,
  type TemplateItem,
  type TemplatesResponse,
  type TestMode,
} from './types'

const MAX_SESSION_HISTORY = 20

const inputClass = 'w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-50 disabled:text-muted'

function formatClock(date: Date): string {
  const hh = String(date.getHours()).padStart(2, '0')
  const mm = String(date.getMinutes()).padStart(2, '0')
  const ss = String(date.getSeconds()).padStart(2, '0')
  return `${hh}:${mm}:${ss}`
}

function landedOnLogin(response: Response): boolean {
  if (!response.redirected) return false
  try {
    return new URL(response.url).pathname === '/login'
  } catch {
    return false
  }
}

async function parseErrorMessage(response: Response): Promise<string> {
  const text = await response.text().catch(() => '')
  let message = ''
  if (text) {
    try {
      const data = JSON.parse(text) as { error?: unknown; message?: unknown; msg?: unknown }
      const value = data.error ?? data.message ?? data.msg
      if (typeof value === 'string') message = value
      else if (value && typeof value === 'object' && 'message' in value && typeof value.message === 'string') message = value.message
    } catch {
      message = text.trim().slice(0, 300)
    }
  }
  if (response.status === 403 && (!message || message.toLowerCase() === 'forbidden')) {
    return '当前账号没有执行该操作的权限（403）'
  }
  return message || `请求失败（HTTP ${response.status}）`
}

// 支持 AbortSignal 的测试请求，登录态过期与错误语义与 lib/api.ts 保持一致。
async function postRun(payload: RunRequest, signal: AbortSignal): Promise<RunResponse> {
  const response = await fetch(`${MODELTEST_API}/run`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    signal,
  })
  if (response.status === 401 || landedOnLogin(response)) {
    redirectToLogin()
    throw new SessionExpiredError()
  }
  if (!response.ok) {
    throw new ApiError(response.status, await parseErrorMessage(response))
  }
  const text = await response.text()
  if (!text) return {}
  try {
    return JSON.parse(text) as RunResponse
  } catch {
    throw new ApiError(response.status, '响应不是有效的 JSON')
  }
}

type PendingTemplateAction =
  | { kind: 'select-saved'; id?: number; category: string }
  | { kind: 'fallback-first' }

export function ModelTestPage() {
  const canWrite = useCanWrite(MODELTEST_NAV_ID)
  const feedback = useFeedback()

  // 铁律 8：URL 与 SK 仅保留在组件内存 state，不写任何持久化存储，刷新即清除。
  const [url, setUrl] = useState('')
  const [sk, setSk] = useState('')
  const [showSk, setShowSk] = useState(false)
  const [model, setModel] = useState('')
  const [mode, setMode] = useState<TestMode>('text')
  const [protocol, setProtocol] = useState<string>(() => resolveProtocol('text'))
  const [catalogFilter, setCatalogFilter] = useState('')

  // 模板选择与当前提示词
  const [selectedCat, setSelectedCat] = useState('')
  const [selectedTplKey, setSelectedTplKey] = useState('')
  const [prompt, setPrompt] = useState('')
  const [answer, setAnswer] = useState('')
  const [tplModalDraft, setTplModalDraft] = useState<TemplateModalDraft | null>(null)
  const [deleting, setDeleting] = useState(false)

  // 运行状态与内存结果历史（严禁保存 url/sk）
  const [running, setRunning] = useState(false)
  const [runningModel, setRunningModel] = useState('')
  const [elapsedSec, setElapsedSec] = useState(0)
  const [runError, setRunError] = useState('')
  const [history, setHistory] = useState<RunRecord[]>([])
  const [activeRunId, setActiveRunId] = useState<number | null>(null)

  const initializedTplRef = useRef(false)
  const lastAppliedDataRef = useRef<typeof templatesRemote.data>(undefined)
  const pendingTplActionRef = useRef<PendingTemplateAction | null>(null)
  const runAbortRef = useRef<AbortController | null>(null)
  const runSeqRef = useRef(0)

  // 响应顶栏「刷新」：useRemote 监听 useApp().refreshToken 自动重载目录与模板。
  const catalogRemote = useRemote('modeltest-catalog', async (signal) => {
    const resp = await getJSON<CatalogResponse>(`${MODELTEST_API}/catalog`, { signal })
    return resp.categories ?? []
  })

  const templatesRemote = useRemote('modeltest-templates', async (signal) => {
    const [promptsResp, templatesResp] = await Promise.all([
      getJSON<PromptsResponse>(`${MODELTEST_API}/prompts`, { signal }),
      getJSON<TemplatesResponse>(`${MODELTEST_API}/templates`, { signal }),
    ])
    return {
      builtin: promptsResp.categories ?? [],
      custom: templatesResp.templates ?? [],
    }
  })

  const catalogCategories = catalogRemote.data ?? []
  const filteredCatalog = useMemo(() => {
    const keyword = catalogFilter.trim().toLowerCase()
    if (!keyword) return catalogCategories
    return catalogCategories
      .map((cat) => {
        const labelMatch = cat.label.toLowerCase().includes(keyword) || cat.key.toLowerCase().includes(keyword)
        const models = labelMatch ? cat.models : cat.models.filter((item) => item.name.toLowerCase().includes(keyword))
        return { ...cat, models }
      })
      .filter((cat) => cat.models.length > 0)
  }, [catalogCategories, catalogFilter])

  const templateGroups = useMemo(() => {
    if (!templatesRemote.data) return []
    return mergeTemplates(templatesRemote.data.builtin, templatesRemote.data.custom)
  }, [templatesRemote.data])

  const allTemplates = useMemo(() => templateGroups.flatMap((group) => group.items), [templateGroups])

  const visibleTemplates = useMemo(
    () => (selectedCat ? allTemplates.filter((item) => item.category === selectedCat) : allTemplates),
    [allTemplates, selectedCat],
  )

  const selectedTemplate = useMemo(
    () => visibleTemplates.find((item) => item.key === selectedTplKey) ?? null,
    [visibleTemplates, selectedTplKey],
  )

  const categoryNames = useMemo(() => templateGroups.map((group) => group.name), [templateGroups])

  const categorySelectOptions = useMemo<SelectOption[]>(
    () => [['', '全部分类'], ...categoryNames.map((name) => [name, name] as const)],
    [categoryNames],
  )

  const templateSelectOptions = useMemo<SelectOption[]>(() => {
    if (!visibleTemplates.length) return [['', '该分类暂无模板']]
    return visibleTemplates.map((item) => [item.key, `${item.category} · ${item.title || '未命名'}`] as const)
  }, [visibleTemplates])

  const protocolOptions = useMemo<ReadonlyArray<SelectOption>>(
    () => PROTOCOLS_BY_MODE[mode] ?? PROTOCOLS_BY_MODE.text,
    [mode],
  )

  // 模板加载完成后的选中同步：
  // - 首次加载自动选中第一条并带入提示词与期望答案；
  // - 保存自定义模板后选中刚保存的条目并带入最新内容；
  // - 删除模板后回落到当前分类首条；
  // - 顶栏刷新时若当前选中条目仍存在，保留用户在提示词框中的编辑。
  useEffect(() => {
    if (!templatesRemote.data || lastAppliedDataRef.current === templatesRemote.data) return
    lastAppliedDataRef.current = templatesRemote.data
    const pending = pendingTplActionRef.current
    pendingTplActionRef.current = null

    if (pending?.kind === 'select-saved') {
      const target =
        (pending.id !== undefined
          ? allTemplates.find((item) => !item.builtin && item.id === pending.id)
          : undefined) ?? allTemplates.find((item) => !item.builtin && item.category === pending.category)
      if (target) {
        if (selectedCat && selectedCat !== target.category) {
          setSelectedCat('')
        }
        setSelectedTplKey(target.key)
        setPrompt(target.prompt)
        setAnswer(target.answer)
        initializedTplRef.current = true
        return
      }
    }

    if (pending?.kind === 'fallback-first' || !initializedTplRef.current) {
      initializedTplRef.current = true
      const pool = selectedCat ? allTemplates.filter((item) => item.category === selectedCat) : allTemplates
      const first = pool[0] ?? allTemplates[0] ?? null
      if (!pool.length && selectedCat) {
        setSelectedCat('')
      }
      if (first) {
        setSelectedTplKey(first.key)
        setPrompt(first.prompt)
        setAnswer(first.answer)
      } else {
        setSelectedTplKey('')
        setPrompt('')
        setAnswer('')
      }
      return
    }

    // 常规刷新：原选中模板若被他人删除则回落，否则不覆盖用户正在编辑的提示词。
    if (selectedTplKey && !allTemplates.some((item) => item.key === selectedTplKey)) {
      const pool = selectedCat ? allTemplates.filter((item) => item.category === selectedCat) : allTemplates
      const first = pool[0] ?? allTemplates[0] ?? null
      if (!pool.length && selectedCat) setSelectedCat('')
      setSelectedTplKey(first?.key ?? '')
    }
  }, [templatesRemote.data, allTemplates, selectedCat, selectedTplKey])

  // 测试进行中的计时反馈
  useEffect(() => {
    if (!running) return
    setElapsedSec(0)
    const timer = window.setInterval(() => {
      setElapsedSec((prev) => prev + 1)
    }, 1000)
    return () => window.clearInterval(timer)
  }, [running])

  // 组件卸载时中止在途请求
  useEffect(() => () => runAbortRef.current?.abort(), [])

  function handleModeChange(nextValue: string) {
    const nextMode: TestMode = nextValue === 'image' ? 'image' : 'text'
    setMode(nextMode)
    setProtocol((current) => resolveProtocol(nextMode, current))
  }

  function handleSelectCatalogModel(item: CatalogModel) {
    const nextMode: TestMode = item.mode === 'image' ? 'image' : 'text'
    setModel(item.name)
    setMode(nextMode)
    setProtocol(resolveProtocol(nextMode, item.protocol))
  }

  function handleCategoryChange(nextCategory: string) {
    setSelectedCat(nextCategory)
    const nextVisible = nextCategory ? allTemplates.filter((item) => item.category === nextCategory) : allTemplates
    const first = nextVisible[0] ?? null
    if (first) {
      setSelectedTplKey(first.key)
      setPrompt(first.prompt)
      setAnswer(first.answer)
    } else {
      setSelectedTplKey('')
      setPrompt('')
      setAnswer('')
    }
  }

  function handleTemplateChange(nextKey: string) {
    const found = visibleTemplates.find((item) => item.key === nextKey) ?? null
    setSelectedTplKey(found?.key ?? '')
    if (found) {
      setPrompt(found.prompt)
      setAnswer(found.answer)
    }
  }

  function openCreateTemplate() {
    setTplModalDraft({
      title: '',
      category: selectedCat || categoryNames[0] || '',
      prompt: '',
      answer: '',
      params: '',
      sort: 0,
    })
  }

  function openCopyTemplate(item: TemplateItem) {
    setTplModalDraft({
      title: item.title,
      category: item.category,
      prompt: item.prompt,
      answer: item.answer,
      params: '',
      sort: 0,
    })
  }

  function openEditTemplate(item: TemplateItem) {
    if (item.builtin || !item.id) return
    setTplModalDraft({
      id: item.id,
      title: item.title,
      category: item.category,
      prompt: item.prompt,
      answer: item.answer,
      params: item.params,
      sort: item.sort,
    })
  }

  async function handleDeleteTemplate(item: TemplateItem) {
    if (!canWrite || item.builtin || !item.id || deleting) return
    const ok = await feedback.confirm({
      title: '确认删除',
      message: `确认删除模板「${item.title}」？此操作不可撤销。`,
      confirmText: '删除',
      cancelText: '取消',
      danger: true,
    })
    if (!ok) return

    setDeleting(true)
    try {
      await sendJSON<{ ok?: boolean }>('DELETE', withQuery(`${MODELTEST_API}/templates`, { id: item.id }))
      feedback.toast('已删除', { type: 'ok' })
      pendingTplActionRef.current = { kind: 'fallback-first' }
      void templatesRemote.reload()
    } catch (err) {
      const msg = describeError(err)
      if (msg) feedback.toast(msg, { type: 'err' })
    } finally {
      setDeleting(false)
    }
  }

  function handleCancelRun() {
    runAbortRef.current?.abort()
    runAbortRef.current = null
    setRunning(false)
    feedback.toast('已取消本次测试')
  }

  async function runTest() {
    if (!canWrite || running) return
    const trimmedModel = model.trim()
    if (!trimmedModel) {
      feedback.toast('请填写模型', { type: 'err' })
      return
    }
    const trimmedUrl = url.trim()
    const trimmedSk = sk.trim()
    if (!trimmedUrl || !trimmedSk) {
      feedback.toast('API 地址和 SK 必填', { type: 'err' })
      return
    }
    const trimmedPrompt = prompt.trim()
    if (!trimmedPrompt) {
      feedback.toast('请先填写提示词', { type: 'err' })
      return
    }
    const trimmedAnswer = answer.trim()

    runAbortRef.current?.abort()
    const controller = new AbortController()
    runAbortRef.current = controller

    setRunning(true)
    setRunningModel(trimmedModel)
    setRunError('')

    try {
      const resp = await postRun(
        {
          url: trimmedUrl,
          sk: trimmedSk,
          model: trimmedModel,
          mode,
          protocol,
          prompt: trimmedPrompt,
          answer: trimmedAnswer,
        },
        controller.signal,
      )
      const results = resp.results ?? []
      const total = resp.total ?? results.length
      const passed = resp.passed ?? results.filter((item) => item.ok).length
      runSeqRef.current += 1
      const record: RunRecord = {
        id: runSeqRef.current,
        ranAt: formatClock(new Date()),
        model: trimmedModel,
        mode,
        protocol,
        prompt: trimmedPrompt,
        answer: trimmedAnswer,
        total,
        passed,
        results,
      }
      setHistory((prev) => [record, ...prev].slice(0, MAX_SESSION_HISTORY))
      setActiveRunId(record.id)
    } catch (err) {
      if (isAbort(err) || err instanceof SessionExpiredError) return
      const message = describeError(err)
      setRunError(message || '请求失败')
    } finally {
      if (runAbortRef.current === controller) {
        runAbortRef.current = null
        setRunning(false)
      }
    }
  }

  return (
    <>
      <PageHeader
        title="模型测试"
        description="手动输入模型，或点击候选自动带入协议；模板从下拉选择"
        badge={!canWrite ? <Badge tone="neutral">只读模式</Badge> : undefined}
      />

      {/* 铁律 8 顶部安全提示 */}
      <div className="flex items-start gap-2.5 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-relaxed text-amber-900">
        <Icon name="shield" size={16} className="mt-0.5 shrink-0 text-amber-700" />
        <span>
          <strong className="font-semibold">零持久化：</strong>
          URL 和 SK 仅用于本次请求，测完即丢，不写数据库、不入浏览器缓存，刷新页面即清除。
        </span>
      </div>

      <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-[380px_minmax(0,1fr)] xl:grid-cols-[400px_minmax(0,1fr)]">
        {/* 左栏：连接与模型选择 */}
        <Panel title="连接 & 模型" bodyClassName="space-y-4 p-5">
          <Field label="API 地址 *">
            <input
              type="url"
              className={inputClass}
              value={url}
              onChange={(event) => setUrl(event.target.value)}
              placeholder="https://any.newapi.site"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>

          <div className="space-y-2">
            <Field label="API Key (SK) *">
              <div className="relative">
                <input
                  type={showSk ? 'text' : 'password'}
                  className={cx(inputClass, 'pr-14')}
                  value={sk}
                  onChange={(event) => setSk(event.target.value)}
                  placeholder="sk-..."
                  autoComplete="new-password"
                  spellCheck={false}
                />
                <button
                  type="button"
                  onClick={() => setShowSk((prev) => !prev)}
                  className="absolute top-1/2 right-2 -translate-y-1/2 rounded-md px-2 py-1 text-xs font-medium text-muted hover:bg-slate-100 hover:text-ink"
                >
                  {showSk ? '隐藏' : '显示'}
                </button>
              </div>
            </Field>
            <div className="flex items-center gap-1.5 rounded-lg border border-amber-200 bg-amber-50/90 px-2.5 py-2 text-[11px] text-amber-900">
              <Icon name="key" size={13} className="shrink-0 text-amber-700" />
              <span>SK 不保存，仅本次请求使用，刷新即清除</span>
            </div>
          </div>

          <Field label="模型名称 *">
            <input
              type="text"
              className={inputClass}
              value={model}
              onChange={(event) => setModel(event.target.value)}
              placeholder="可手动输入任意模型"
              spellCheck={false}
            />
          </Field>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Select label="模态" value={mode} onChange={handleModeChange} options={MODE_OPTIONS} />
            <Select label="协议" value={protocol} onChange={setProtocol} options={protocolOptions} />
          </div>

          <div className="border-t border-line pt-4">
            <div className="mb-2.5 flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-muted">候选模型（点击自动带入协议）</span>
              {catalogCategories.length > 0 && (
                <span className="num text-[11px] text-muted">
                  {catalogCategories.reduce((sum, cat) => sum + cat.models.length, 0)} 个候选
                </span>
              )}
            </div>

            {catalogCategories.length > 0 && (
              <div className="relative mb-3">
                <Icon name="search" size={14} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
                <input
                  type="text"
                  value={catalogFilter}
                  onChange={(event) => setCatalogFilter(event.target.value)}
                  placeholder="筛选候选模型或厂商…"
                  className={cx(
                    'w-full rounded-lg border border-line bg-slate-50/70 py-2 pr-8 pl-8 text-xs text-ink placeholder:text-muted focus:bg-white',
                  )}
                />
                {catalogFilter && (
                  <button
                    type="button"
                    aria-label="清空模型筛选"
                    onClick={() => setCatalogFilter('')}
                    className="absolute top-1/2 right-1.5 flex size-6 -translate-y-1/2 items-center justify-center rounded text-muted hover:bg-slate-200/70 hover:text-ink"
                  >
                    <Icon name="close" size={13} />
                  </button>
                )}
              </div>
            )}

            {catalogRemote.error && (
              <div className="mb-3">
                <ErrorBanner message={catalogRemote.error} onRetry={() => void catalogRemote.reload()} />
              </div>
            )}

            {catalogRemote.loading ? (
              <Skeleton rows={4} className="p-0" />
            ) : filteredCatalog.length === 0 ? (
              <div className="rounded-lg border border-dashed border-line py-6 text-center text-xs text-muted">
                {catalogFilter.trim() ? '没有匹配的候选模型，可直接在上方输入框手动输入' : '暂无候选模型'}
              </div>
            ) : (
              <div className="scrollbar max-h-[430px] space-y-3 overflow-y-auto pr-1">
                {filteredCatalog.map((cat) => {
                  const dotColor = categoryColor(cat.key, cat.label)
                  return (
                    <div key={cat.key}>
                      <div className="mb-1.5 flex items-center gap-1.5 text-[11px] font-semibold text-muted">
                        <span className="size-2.5 shrink-0 rounded-[3px]" style={{ backgroundColor: dotColor }} />
                        <span>{cat.label}</span>
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {cat.models.map((item) => {
                          const active = model.trim() === item.name
                          return (
                            <button
                              key={`${cat.key}:${item.name}`}
                              type="button"
                              aria-pressed={active}
                              onClick={() => handleSelectCatalogModel(item)}
                              className={cx(
                                'max-w-full truncate rounded-full border px-2.5 py-1 text-xs leading-snug whitespace-nowrap transition',
                                active
                                  ? 'border-accent bg-accent font-medium text-white'
                                  : 'border-line bg-white text-slate-600 hover:border-accent hover:text-accent',
                              )}
                            >
                              {item.name}
                            </button>
                          )
                        })}
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </Panel>

        {/* 右栏：提示词模板 + 测试结果 */}
        <div className="min-w-0 space-y-5">
          <Panel
            title={
              <span className="inline-flex flex-wrap items-center gap-2">
                <span>提示词模板</span>
                <span className="text-xs font-normal text-muted">
                  {selectedTemplate ? selectedTemplate.title || '已选' : '未选'}
                </span>
                {selectedTemplate && (
                  <Badge tone={selectedTemplate.builtin ? 'info' : 'neutral'}>
                    {selectedTemplate.builtin ? '内置' : '自定义'}
                  </Badge>
                )}
              </span>
            }
            extra={
              <Btn
                size="sm"
                variant="primary"
                icon="plus"
                disabled={!canWrite}
                title={canWrite ? undefined : READONLY_TITLE}
                onClick={openCreateTemplate}
              >
                新增模板
              </Btn>
            }
            bodyClassName="space-y-4 p-5"
          >
            {templatesRemote.error && (
              <ErrorBanner message={templatesRemote.error} onRetry={() => void templatesRemote.reload()} />
            )}

            {templatesRemote.loading ? (
              <Skeleton rows={3} className="p-0" />
            ) : (
              <>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  <Select
                    label="模板分类"
                    value={selectedCat}
                    onChange={handleCategoryChange}
                    options={categorySelectOptions}
                  />
                  <Select
                    label="模板"
                    value={selectedTplKey}
                    onChange={handleTemplateChange}
                    options={templateSelectOptions}
                  />
                </div>

                {selectedTemplate && (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-slate-50 px-3 py-2">
                    <span className="text-xs text-muted">
                      {selectedTemplate.desc
                        ? selectedTemplate.desc
                        : selectedTemplate.builtin
                          ? '内置模板（可复制为自定义后编辑）'
                          : '自定义模板（可随时编辑或删除）'}
                    </span>
                    <div className="flex flex-wrap items-center gap-2">
                      {selectedTemplate.builtin ? (
                        <Btn
                          size="sm"
                          icon="copy"
                          disabled={!canWrite}
                          title={canWrite ? undefined : READONLY_TITLE}
                          onClick={() => openCopyTemplate(selectedTemplate)}
                        >
                          复制为自定义
                        </Btn>
                      ) : (
                        <>
                          <Btn
                            size="sm"
                            icon="edit"
                            disabled={!canWrite}
                            title={canWrite ? undefined : READONLY_TITLE}
                            onClick={() => openEditTemplate(selectedTemplate)}
                          >
                            编辑
                          </Btn>
                          <Btn
                            size="sm"
                            variant="danger"
                            icon="trash"
                            disabled={!canWrite || deleting}
                            title={canWrite ? undefined : READONLY_TITLE}
                            onClick={() => void handleDeleteTemplate(selectedTemplate)}
                          >
                            删除
                          </Btn>
                        </>
                      )}
                    </div>
                  </div>
                )}
              </>
            )}

            <Field label="当前提示词（可编辑）" hint="支持按 Ctrl/⌘ + Enter 快速发起测试">
              <textarea
                rows={4}
                className={cx(inputClass, 'resize-y')}
                value={prompt}
                onChange={(event) => setPrompt(event.target.value)}
                onKeyDown={(event) => {
                  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter' && canWrite && !running) {
                    event.preventDefault()
                    void runTest()
                  }
                }}
                placeholder="输入测试提示词，或从上方选择预设模板"
              />
            </Field>

            <Input
              label="期望答案（可选，留空=不判分）"
              value={answer}
              onChange={setAnswer}
              placeholder="如：Claude / 否"
            />

            <div className="flex flex-wrap items-center gap-2 pt-1">
              <Btn
                variant="primary"
                icon="zap"
                className="flex-1"
                disabled={!canWrite || running}
                title={canWrite ? undefined : READONLY_TITLE}
                onClick={() => void runTest()}
              >
                {running ? `测试中（${elapsedSec}s）…` : '发起测试'}
              </Btn>
              {running && (
                <Btn onClick={handleCancelRun}>
                  取消
                </Btn>
              )}
            </div>
          </Panel>

          <ResultPanel
            running={running}
            runningModel={runningModel}
            elapsedSec={elapsedSec}
            runError={runError}
            history={history}
            activeRunId={activeRunId}
            onSelectRun={setActiveRunId}
            onCancelRun={handleCancelRun}
            onRetry={() => void runTest()}
            onClear={() => {
              setHistory([])
              setActiveRunId(null)
              setRunError('')
            }}
          />
        </div>
      </div>

      {tplModalDraft && (
        <TemplateModal
          draft={tplModalDraft}
          categories={categoryNames}
          canWrite={canWrite}
          onClose={() => setTplModalDraft(null)}
          onSaved={(saved) => {
            setTplModalDraft(null)
            pendingTplActionRef.current = { kind: 'select-saved', id: saved.id, category: saved.category }
            void templatesRemote.reload()
          }}
        />
      )}
    </>
  )
}
