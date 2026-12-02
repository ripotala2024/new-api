import { useState } from 'react'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, Empty, ErrorBanner, Panel, cx } from '../../components/ui'
import { protocolLabel, type RunRecord, type TestResult } from './types'

async function copyText(text: string): Promise<boolean> {
  if (!text) return false
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // 非 HTTPS 内网环境回退到临时 textarea 复制。
    }
  }
  const el = document.createElement('textarea')
  el.value = text
  el.setAttribute('readonly', '')
  el.style.position = 'fixed'
  el.style.opacity = '0'
  document.body.appendChild(el)
  el.select()
  let ok = false
  try {
    ok = document.execCommand('copy')
  } finally {
    document.body.removeChild(el)
  }
  return ok
}

function downloadJSON(filename: string, data: unknown) {
  const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

function safeFilenamePart(raw: string): string {
  return raw.replace(/[^a-zA-Z0-9._-]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 48) || 'result'
}

function summarizeRun(run: RunRecord | null, running: boolean): string {
  if (running) return '测试中…'
  if (!run) return '未测试'
  const failed = Math.max(0, run.total - run.passed)
  return `${run.total} 个模型 · ${run.passed} 成功${failed > 0 ? ` · ${failed} 失败` : ''}`
}

function resultCopyPayload(result: TestResult): string {
  if (!result.ok) return result.err || '未知错误'
  if (result.content) return result.content
  if (result.image_url) return result.image_url
  return ''
}

function ResultCard({
  result,
  run,
  onCopy,
  onPreviewImage,
}: {
  result: TestResult
  run: RunRecord
  onCopy: (text: string) => void
  onPreviewImage: (url: string, model: string) => void
}) {
  const [imgBroken, setImgBroken] = useState(false)
  const copyable = resultCopyPayload(result)

  return (
    <div className="space-y-2.5 py-4 first:pt-0 last:pb-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="font-mono text-sm font-semibold break-all text-ink">{result.model}</span>
          <Badge tone={result.ok ? 'good' : 'bad'}>{result.status || (result.ok ? 200 : 'ERR')}</Badge>
          <Badge tone="neutral">{protocolLabel(run.protocol)}</Badge>
        </div>
        {copyable && (
          <Btn size="sm" variant="ghost" icon="copy" onClick={() => onCopy(copyable)}>
            复制内容
          </Btn>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted">
        <span className="inline-flex items-center gap-1">
          <Icon name="clock" size={13} />
          延迟 <b className="num font-semibold text-ink">{result.latency_ms}ms</b>
        </span>
        <span className="num">时间 {run.ranAt}</span>
        {run.mode === 'image' && <span>模态：画图</span>}
      </div>

      {!result.ok ? (
        <div className="rounded-lg border border-rose-200 bg-rose-50 px-3 py-2.5 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-rose-700">
          {result.err || '未知错误'}
        </div>
      ) : result.image_url ? (
        <div className="space-y-2">
          {!imgBroken ? (
            <button
              type="button"
              onClick={() => onPreviewImage(result.image_url || '', result.model)}
              className="group relative inline-block overflow-hidden rounded-lg border border-line bg-slate-50 transition hover:border-accent"
              title="点击查看大图"
            >
              <img
                src={result.image_url}
                alt={`${result.model} 生成图片`}
                className="max-h-72 max-w-full object-contain"
                onError={() => setImgBroken(true)}
              />
            </button>
          ) : (
            <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
              图片预览加载失败，可尝试新窗口打开或复制图片地址。
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2">
            {!imgBroken && (
              <Btn size="sm" onClick={() => onPreviewImage(result.image_url || '', result.model)}>
                查看大图
              </Btn>
            )}
            {result.image_url.startsWith('http') && (
              <a
                href={result.image_url}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-white px-2.5 py-1.5 text-xs font-medium text-ink transition hover:bg-slate-50"
              >
                <Icon name="external" size={14} />
                新标签打开
              </a>
            )}
          </div>
        </div>
      ) : result.content ? (
        <div className="scrollbar max-h-80 overflow-y-auto rounded-lg border border-line bg-slate-50 px-3.5 py-3 text-[13px] leading-relaxed break-words whitespace-pre-wrap text-ink">
          {result.content}
        </div>
      ) : (
        <div className="rounded-lg border border-dashed border-line bg-slate-50/70 px-3.5 py-3 text-xs text-muted">
          模型返回空内容
        </div>
      )}

      {result.verdict === 'pass' && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-emerald-200 bg-emerald-50 px-3 py-2 text-xs font-semibold text-emerald-800">
          <Icon name="check" size={15} />
          <span>符合期望答案</span>
          {run.answer && <span className="font-normal text-emerald-700">（期望包含：{run.answer}）</span>}
        </div>
      )}

      {result.verdict === 'fail' && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs font-semibold text-rose-800">
          <Icon name="alert" size={15} />
          <span>不符合期望答案</span>
          {run.answer && <span className="font-normal text-rose-700">（期望包含：{run.answer}）</span>}
        </div>
      )}
    </div>
  )
}

export function ResultPanel({
  running,
  runningModel,
  elapsedSec,
  runError,
  history,
  activeRunId,
  onSelectRun,
  onCancelRun,
  onRetry,
  onClear,
}: {
  running: boolean
  runningModel: string
  elapsedSec: number
  runError: string
  history: RunRecord[]
  activeRunId: number | null
  onSelectRun: (id: number) => void
  onCancelRun: () => void
  onRetry: () => void
  onClear: () => void
}) {
  const feedback = useFeedback()
  const [preview, setPreview] = useState<{ url: string; model: string } | null>(null)

  const activeRun = history.find((item) => item.id === activeRunId) ?? history[0] ?? null
  const summary = summarizeRun(activeRun, running)

  async function handleCopyText(text: string) {
    const ok = await copyText(text)
    if (ok) {
      feedback.toast('已复制到剪贴板', { type: 'ok' })
    } else {
      feedback.toast('复制失败，请手动选中复制', { type: 'err' })
    }
  }

  function handleExportJSON() {
    if (!activeRun) return
    // 铁律 8：导出数据严格不含 URL 与 SK，仅导出本次测得的结构化结果。
    const payload = {
      ran_at: activeRun.ranAt,
      model: activeRun.model,
      mode: activeRun.mode,
      protocol: activeRun.protocol,
      prompt: activeRun.prompt,
      answer: activeRun.answer,
      total: activeRun.total,
      passed: activeRun.passed,
      results: activeRun.results,
    }
    const stamp = activeRun.ranAt.replace(/[:\s]/g, '-')
    downloadJSON(`modeltest-${safeFilenamePart(activeRun.model)}-${stamp}.json`, payload)
    feedback.toast('已导出测试结果 JSON', { type: 'ok' })
  }

  function handleCopyAll() {
    if (!activeRun || !activeRun.results.length) return
    const text = activeRun.results
      .map((item) => {
        const body = resultCopyPayload(item) || '（无文本输出）'
        if (activeRun.results.length === 1) return body
        return `[${item.model}] (${item.ok ? item.status || 200 : item.status || 'ERR'}, ${item.latency_ms}ms)\n${body}`
      })
      .join('\n\n')
    void handleCopyText(text)
  }

  return (
    <>
      <Panel
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>测试结果</span>
            <span className="text-xs font-normal text-muted">{summary}</span>
          </span>
        }
        extra={
          activeRun && !running ? (
            <div className="flex flex-wrap items-center gap-1.5">
              {activeRun.results.length > 0 && (
                <>
                  <Btn size="sm" icon="copy" onClick={handleCopyAll}>
                    复制结果
                  </Btn>
                  <Btn size="sm" icon="download" onClick={handleExportJSON}>
                    导出 JSON
                  </Btn>
                </>
              )}
              <Btn size="sm" variant="ghost" onClick={onClear}>
                清空
              </Btn>
            </div>
          ) : undefined
        }
        bodyClassName="p-5"
      >
        {running ? (
          <div className="flex flex-col items-center justify-center gap-3 py-10 text-center">
            <div className="flex items-center gap-2.5 text-sm text-ink">
              <span className="size-4 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
              <span>
                正在测试 <span className="font-mono font-semibold">{runningModel}</span>，请稍候…
              </span>
            </div>
            <div className="num text-xs text-muted">已等待 {elapsedSec}s（单次超时 60s）</div>
            <Btn size="sm" onClick={onCancelRun}>
              取消测试
            </Btn>
          </div>
        ) : (
          <div className="space-y-4">
            <ErrorBanner message={runError} onRetry={onRetry} />

            {activeRun ? (
              activeRun.results.length > 0 ? (
                <div className="divide-y divide-line">
                  {activeRun.results.map((item, idx) => (
                    <ResultCard
                      key={`${activeRun.id}-${item.model}-${idx}`}
                      result={item}
                      run={activeRun}
                      onCopy={(text) => void handleCopyText(text)}
                      onPreviewImage={(url, model) => setPreview({ url, model })}
                    />
                  ))}
                </div>
              ) : (
                <Empty icon="flask" text="无结果" />
              )
            ) : !runError ? (
              <Empty icon="flask" text="填写连接信息后发起测试" />
            ) : null}

            {history.length > 1 && (
              <div className="border-t border-line pt-4">
                <div className="mb-2 flex items-center justify-between gap-2 text-xs text-muted">
                  <span>本次会话记录（{history.length} 条 · 仅存内存，不含 URL/SK）</span>
                </div>
                <div className="scrollbar flex max-h-40 flex-col gap-1.5 overflow-y-auto">
                  {history.map((item) => {
                    const selected = item.id === activeRun?.id
                    const first = item.results[0]
                    return (
                      <button
                        key={item.id}
                        type="button"
                        onClick={() => onSelectRun(item.id)}
                        className={cx(
                          'flex w-full items-center justify-between gap-3 rounded-lg border px-3 py-2 text-left text-xs transition',
                          selected
                            ? 'border-accent bg-teal-50/50 text-ink'
                            : 'border-line bg-white text-muted hover:border-slate-300 hover:bg-slate-50',
                        )}
                      >
                        <span className="flex min-w-0 items-center gap-2">
                          <span
                            className={cx(
                              'size-2 shrink-0 rounded-full',
                              item.passed === item.total && item.total > 0 ? 'bg-emerald-500' : 'bg-rose-500',
                            )}
                          />
                          <span className="truncate font-mono font-medium text-ink">{item.model}</span>
                          {first?.verdict === 'pass' && <Badge tone="good">通过</Badge>}
                          {first?.verdict === 'fail' && <Badge tone="bad">未通过</Badge>}
                        </span>
                        <span className="num flex shrink-0 items-center gap-3 text-muted">
                          {first && <span>{first.latency_ms}ms</span>}
                          <span>{item.ranAt}</span>
                        </span>
                      </button>
                    )
                  })}
                </div>
              </div>
            )}
          </div>
        )}
      </Panel>

      {preview && (
        <Modal
          mode="display"
          size="lg"
          title={`图片预览 · ${preview.model}`}
          onClose={() => setPreview(null)}
          footer={
            <>
              {preview.url.startsWith('http') && (
                <a
                  href={preview.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-2 rounded-lg border border-line bg-white px-3.5 py-2 text-sm font-medium text-ink hover:bg-slate-50"
                >
                  <Icon name="external" size={16} />
                  新标签打开
                </a>
              )}
              <Btn variant="primary" onClick={() => setPreview(null)}>
                关闭
              </Btn>
            </>
          }
        >
          <div className="flex justify-center">
            <img src={preview.url} alt={`${preview.model} 原图`} className="max-h-[70vh] max-w-full rounded-lg object-contain" />
          </div>
        </Modal>
      )}
    </>
  )
}
