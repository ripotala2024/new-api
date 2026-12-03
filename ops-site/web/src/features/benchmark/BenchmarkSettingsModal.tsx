import { useState } from 'react'
import { Modal } from '../../components/Overlay'
import { useFeedback } from '../../components/Feedback'
import { Badge, Btn, Field, Input } from '../../components/ui'
import { describeError, sendJSON } from '../../lib/api'
import { useSubmitting } from '../../lib/useRemote'
import { API, SOFT_Q, SOFT_W, type BenchmarkConfigResponse, type BenchmarkModel, type BenchmarkParams } from './types'

type Draft = {
  base_url: string
  timeout_sec: string
  stream: string
  prompt_target_tokens: string
  max_tokens: string
  temperature: string
  categories: string
}

function paramsDraft(p: Partial<BenchmarkParams>): Draft {
  return {
    base_url: p.base_url ?? '',
    timeout_sec: p.timeout_sec === undefined ? '' : String(p.timeout_sec),
    stream: p.stream === undefined ? '' : String(p.stream),
    prompt_target_tokens: p.prompt_target_tokens === undefined ? '' : String(p.prompt_target_tokens),
    max_tokens: p.max_tokens === undefined ? '' : String(p.max_tokens),
    temperature: p.temperature === undefined ? '' : String(p.temperature),
    categories: p.categories?.join(', ') ?? '',
  }
}

function paramsBody(d: Draft, inherit: boolean) {
  const value = (v: string) => inherit && v.trim() === '' ? null : v.trim()
  const numeric = (v: string) => {
    if (inherit && v.trim() === '') return null
    if (v.trim() === '' || !Number.isFinite(Number(v))) throw new Error('请填写有效数值')
    return Number(v)
  }
  return {
    base_url: value(d.base_url),
    timeout_sec: numeric(d.timeout_sec),
    stream: d.stream === '' && inherit ? null : d.stream === 'true',
    prompt_target_tokens: numeric(d.prompt_target_tokens),
    max_tokens: numeric(d.max_tokens),
    temperature: numeric(d.temperature),
    categories: d.categories.trim() === '' && inherit ? null : d.categories.split(/[,，\s]+/).filter(Boolean),
  }
}

function ParamsFields({ draft, setDraft, defaults, categories }: {
  draft: Draft
  setDraft: (draft: Draft) => void
  defaults?: BenchmarkParams
  categories: string[]
}) {
  function change(key: keyof Draft, value: string) { setDraft({ ...draft, [key]: value }) }
  const placeholder = (key: keyof BenchmarkParams) => defaults ? String(defaults[key]) : undefined
  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <Input className="sm:col-span-2" label="Base URL" value={draft.base_url} onChange={(v) => change('base_url', v)} placeholder={placeholder('base_url')} />
      <Input label="请求超时（秒）" type="number" min={1} max={3600} value={draft.timeout_sec} onChange={(v) => change('timeout_sec', v)} placeholder={placeholder('timeout_sec')} />
      <Field label="输出模式">
        <select className="rounded-lg border border-line bg-white px-3 py-2.5 text-sm" value={draft.stream} onChange={(e) => change('stream', e.target.value)}>
          {defaults && <option value="">继承全局（{defaults.stream ? '流式' : '非流式'}）</option>}
          <option value="true">流式</option>
          <option value="false">非流式</option>
        </select>
      </Field>
      <Input label="Prompt 目标 Token" type="number" min={1000} max={2000000} value={draft.prompt_target_tokens} onChange={(v) => change('prompt_target_tokens', v)} placeholder={placeholder('prompt_target_tokens')} />
      <Input label="最大输出 Token" type="number" min={100} max={2000000} value={draft.max_tokens} onChange={(v) => change('max_tokens', v)} placeholder={placeholder('max_tokens')} />
      <Input label="Temperature" type="number" min={0} max={2} step={0.01} value={draft.temperature} onChange={(v) => change('temperature', v)} placeholder={placeholder('temperature')} />
      <Input label="题库类目（逗号分隔）" value={draft.categories} onChange={(v) => change('categories', v)} placeholder={defaults?.categories.join(', ')} hint={`可选：${categories.join('、')}`} />
    </div>
  )
}

type SKMode = 'keep' | 'replace' | 'clear'

function SKFields({ configured, available, mode, setMode, sk, setSK, fallback }: {
  configured: boolean
  available: boolean
  mode: SKMode
  setMode: (mode: SKMode) => void
  sk: string
  setSK: (value: string) => void
  fallback: string
}) {
  return (
    <div className="space-y-2 rounded-lg border border-line p-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm font-semibold">压测 SK</span>
        <Badge tone={configured ? 'good' : 'neutral'}>{configured ? '已加密保存' : '未单独设置'}</Badge>
      </div>
      <Field label="密钥操作">
        <select className="rounded-lg border border-line bg-white px-3 py-2.5 text-sm" value={mode} onChange={(e) => { setMode(e.target.value as SKMode); setSK('') }}>
          <option value="keep">保持现状</option>
          <option value="replace" disabled={!available}>设置 / 更换 SK</option>
          <option value="clear">清除已保存 SK · {fallback}</option>
        </select>
      </Field>
      {mode === 'replace' && <Field label="新的 SK"><input type="password" autoComplete="new-password" className="rounded-lg border border-line px-3 py-2.5 text-sm" value={sk} onChange={(e) => setSK(e.target.value)} /></Field>}
      <p className="text-xs leading-relaxed text-muted">{available ? '密钥仅在提交时发送，服务端 AES-256-GCM 加密保存，不会回显。' : '未配置可用 OPS_SECRET_KEY，暂不能新增或更换密钥。'}</p>
    </div>
  )
}

const credentialLabels: Record<BenchmarkModel['credential_source'], string> = { model: '模型 SK', global: '全局 SK', env: '环境变量 SK', missing: '未配置 SK' }

export function BenchmarkSettingsModal({ config, canWrite, onClose, onSaved }: {
  config: BenchmarkConfigResponse
  canWrite: boolean
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const [tab, setTab] = useState<'global' | 'models'>('global')
  const [globalDraft, setGlobalDraft] = useState(() => paramsDraft(config.defaults ?? {}))
  const [retainDays, setRetainDays] = useState(String(config.retain_days ?? 7))
  const [model, setModel] = useState<BenchmarkModel | null | undefined>(undefined)
  const [modelDraft, setModelDraft] = useState<Draft>(() => paramsDraft({}))
  const [name, setName] = useState('')
  const [workers, setWorkers] = useState('1')
  const [qps, setQps] = useState('1')
  const [skMode, setSKMode] = useState<SKMode>('keep')
  const [sk, setSK] = useState('')
  const [error, setError] = useState('')
  const submit = useSubmitting()
  const feedback = useFeedback()
  const defaults = config.defaults
  const categories = config.available_categories ?? []
  const available = Boolean(config.sk_encryption_available)
  const models = config.models ?? []
  const activeModel = tab === 'models' && model !== undefined

  function resetSecret() { setSKMode('keep'); setSK(''); setError('') }
  function edit(m: BenchmarkModel | null) {
    resetSecret()
    setModel(m)
    setName(m?.name ?? '')
    setWorkers(String(m?.workers ?? 1))
    setQps(String(m?.qps ?? 1))
    setModelDraft(paramsDraft(m?.overrides ?? {}))
  }
  function switchTab(t: 'global' | 'models') { resetSecret(); setTab(t); setModel(undefined) }

  function secretBody() {
    if (skMode === 'replace') {
      if (!sk.trim()) throw new Error('请输入新 SK；如需清空，请选择清除')
      return { sk: sk.trim() }
    }
    return skMode === 'clear' ? { sk: '' } : {}
  }

  async function save() {
    if (!canWrite || !defaults) return
    setError('')
    try {
      let body: unknown
      let url: string
      let method: 'PUT' | 'POST' | 'PATCH'
      if (tab === 'global') {
        const days = Number(retainDays)
        if (!Number.isInteger(days) || days < 1 || days > 365) throw new Error('保留天数需在 1–365 之间')
        if (days < (config.retain_days ?? 7) && !(await feedback.confirm({ title: '缩短压测历史保留期', message: '下一次清理将永久删除超期请求记录，是否继续？', confirmText: '确认保存', danger: true }))) return
        body = { defaults: paramsBody(globalDraft, false), retain_days: days, ...secretBody() }
        method = 'PUT'
        url = `${API}/config`
      } else {
        const w = Number(workers), q = Number(qps)
        if (!name.trim() || !Number.isInteger(w) || w < 1 || !qps.trim() || !Number.isFinite(q) || q < 0) throw new Error('请填写模型名称、有效 Workers 和 QPS')
        if ((w > SOFT_W || q > SOFT_Q) && !(await feedback.confirm({ title: '高负载确认', message: `Workers=${w} / QPS=${q} 超过建议档位，确定保存？`, confirmText: '确认保存', danger: true }))) return
        body = { name: name.trim(), workers: w, qps: q, ...paramsBody(modelDraft, true), ...secretBody() }
        method = model ? 'PATCH' : 'POST'
        url = model ? `${API}/models/${encodeURIComponent(model.name)}` : `${API}/models`
      }
      await submit.run(async () => {
        try {
          const result = await sendJSON<{ restarted_models?: string[]; stopped_models?: string[] }>(method, url, body)
          resetSecret()
          setModel(undefined)
          feedback.toast(`配置已保存${result.restarted_models?.length ? `，已热重启 ${result.restarted_models.length} 个模型` : ''}`, { type: 'ok' })
          await onSaved()
          onClose()
        } catch (err) { setError(describeError(err)) }
      })
    } catch (err) { setError(describeError(err)) }
  }

  async function remove(m: BenchmarkModel) {
    if (!canWrite) return
    if (!(await feedback.confirm({ title: '删除压测模型', message: `删除 ${m.name} 将停止其运行任务并移除配置，历史请求仍按保留期保存。确定删除？`, confirmText: '删除', danger: true }))) return
    await submit.run(async () => {
      try {
        await sendJSON('DELETE', `${API}/models/${encodeURIComponent(m.name)}`)
        feedback.toast('模型已删除', { type: 'ok' })
        await onSaved()
        onClose()
      } catch (err) { setError(describeError(err)) }
    })
  }

  return (
    <Modal title="性能压测 · 在线配置" size="lg" onClose={onClose} footer={<>
      <Btn onClick={onClose}>关闭</Btn>
      {activeModel && <Btn onClick={() => { resetSecret(); setModel(undefined) }}>返回模型列表</Btn>}
      {(tab === 'global' || activeModel) && <Btn variant="primary" disabled={!canWrite || submit.busy} onClick={() => void save()}>{submit.busy ? '保存中…' : '保存配置'}</Btn>}
    </>}>
      <div className="space-y-4">
        <div className="flex gap-2 border-b border-line pb-3">
          <Btn variant={tab === 'global' ? 'primary' : undefined} onClick={() => switchTab('global')}>全局默认配置</Btn>
          <Btn variant={tab === 'models' ? 'primary' : undefined} onClick={() => switchTab('models')}>模型管理 · {models.length}</Btn>
        </div>
        {tab === 'global' ? <>
          <ParamsFields draft={globalDraft} setDraft={setGlobalDraft} categories={categories} />
          <Input label="历史请求保留天数" type="number" min={1} max={365} value={retainDays} onChange={setRetainDays} hint="每小时清理，无需重启服务。" />
          <SKFields configured={Boolean(config.global_sk_configured)} available={available} mode={skMode} setMode={setSKMode} sk={sk} setSK={setSK} fallback={config.env_sk_configured ? '回落 OPS_BENCH_SK' : '当前无环境变量 SK'} />
          <p className="text-xs text-muted">更改全局参数时，仅重启正在运行且实际参数发生变化的模型；单模型覆盖不受影响。</p>
        </> : activeModel ? <>
          <Input label="模型名称（上游 model 字段）" value={name} onChange={setName} disabled={Boolean(model)} />
          <div className="grid grid-cols-2 gap-3">
            <Input label="Workers 并发" type="number" min={1} max={1024} value={workers} onChange={setWorkers} />
            <Input label="QPS（0 = 不限速）" type="number" min={0} max={10000} step={0.1} value={qps} onChange={setQps} />
          </div>
          <p className="text-xs text-muted">以下参数留空即继承全局默认值；已设置的单模型值优先。</p>
          <ParamsFields draft={modelDraft} setDraft={setModelDraft} defaults={defaults} categories={categories} />
          <SKFields configured={Boolean(model?.sk_configured)} available={available} mode={skMode} setMode={setSKMode} sk={sk} setSK={setSK} fallback="继承全局 / OPS_BENCH_SK" />
        </> : <>
          <div className="flex justify-between items-center"><span className="text-sm text-muted">模型配置与凭证来源</span><Btn variant="primary" disabled={!canWrite} onClick={() => edit(null)}>新增模型</Btn></div>
          <div className="divide-y divide-line rounded-lg border border-line">
            {models.map((m) => <div key={m.name} className="flex flex-wrap items-center gap-2 p-3">
              <div className="min-w-0 flex-1"><div className="break-all font-semibold text-sm">{m.name}</div><div className="text-xs text-muted">Workers {m.workers} · QPS {m.qps || '不限'} · {credentialLabels[m.credential_source] ?? '未配置'}</div></div>
              <Btn size="sm" disabled={!canWrite || submit.busy} onClick={() => edit(m)}>编辑</Btn>
              <Btn size="sm" variant="danger" disabled={!canWrite || submit.busy} onClick={() => void remove(m)}>删除</Btn>
            </div>)}
            {!models.length && <p className="p-4 text-sm text-muted">暂无模型，请新增。</p>}
          </div>
        </>}
        {error && <p role="alert" className="text-sm break-words text-rose-600">{error}</p>}
      </div>
    </Modal>
  )
}
