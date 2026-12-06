import { useState } from 'react'
import { Btn, ErrorBanner, Input, Panel, PageHeader, Segmented, Select, Skeleton, Switch } from '../../components/ui'
import { Modal } from '../../components/Overlay'
import { useFeedback } from '../../components/Feedback'
import { getJSON, sendJSON, describeError } from '../../lib/api'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import type { UsersResponse } from './types'

const API = '/admin/api/dingtalk'
type Status = 'pending' | 'approved' | 'rejected' | 'revoked'
type Binding = {
  user_id: string; union_id: string; name: string; state: Status; username: string; account_id: number
  revision: number; suggested_username: string; requested_at: number; updated_at: number; approved_by: string
}
type LoginDiagnostic = { state: string; stage: string; code: string; message: string; platform_code?: number; upstream_http_status?: number; ts?: number }
type Settings = {
  app_key: string; has_app_secret: boolean; enabled: boolean; session_hours: number
  key_version: number; key_fingerprint: string; previous_valid_until: number; bindings: Binding[]
  audit: { ts: number; actor: string; action: string; detail: string }[]
  last_login?: LoginDiagnostic
}
type ConfigDraft = { app_key: string; app_secret: string; enabled: boolean; session_hours: string }
type Filter = 'all' | Status
const LABEL: Record<Status, string> = { pending: '待审批', approved: '已绑定', rejected: '已拒绝', revoked: '已撤销' }
const FILTER: ReadonlyArray<readonly [Filter, string]> = [['pending','待审批'],['approved','已绑定'],['revoked','已撤销'],['rejected','已拒绝'],['all','全部']]
function time(value: number) {
  return value ? new Date(value * 1000).toLocaleString('zh-CN', { hour12: false }) : '—'
}

export function DingTalkAdminPage() {
  const remote = useRemote('dingtalk-admin', signal => getJSON<Settings>(API, { signal, cache: 'no-store' }))
  const users = useRemote('dingtalk-admin-users', signal => getJSON<UsersResponse>('/admin/api/users', { signal }))
  const { confirm, toast } = useFeedback()
  const submitting = useSubmitting()
  const [filter,setFilter] = useState<Filter>('pending')
  const [config,setConfig] = useState<ConfigDraft | null>(null)
  const [approve,setApprove] = useState<Binding | null>(null)
  const [username,setUsername] = useState('')
  const [formError,setFormError] = useState('')
  const [connection,setConnection] = useState<LoginDiagnostic | null>(null)
  const connectionSubmit = useSubmitting()
  const data = remote.data
  const bindings = data?.bindings ?? []
  const eligible = (users.data?.users ?? []).filter(u => u.Status === 1 && !bindings.some(b => b.state === 'approved' && b.account_id === u.ID))
  const selected = filter === 'all' ? bindings : bindings.filter(b => b.state === filter)
  const pending = bindings.filter(b => b.state === 'pending').length
  const approved = bindings.filter(b => b.state === 'approved').length

  async function mutate(path: string, body: unknown, close?: () => void) {
    setFormError('')
    await submitting.run(async () => {
      try {
        await sendJSON('POST', API + path, body)
        close?.()
        toast('操作成功', { type: 'ok' })
        await Promise.all([remote.reload(), users.reload()])
      } catch (error) {
        const message = describeError(error)
        if (message) { setFormError(message); toast(message, { type: 'err' }) }
        await remote.reload()
      }
    })
  }
  async function checkConnection() {
    await connectionSubmit.run(async () => {
      setConnection(null)
      try {
        setConnection(await sendJSON<LoginDiagnostic>('POST', API + '/check-connection', {}))
      } catch (error) {
        const message = describeError(error)
        if (message) toast(message, { type: 'err' })
      }
    })
  }
  function openConfig() {
    if (!data) return
    setFormError('')
    setConfig({ app_key: data.app_key, app_secret: '', enabled: data.enabled, session_hours: String(data.session_hours) })
  }
  async function saveConfig() {
    if (!config || submitting.busy) return
    const hours = Number(config.session_hours)
    if (!Number.isInteger(hours) || hours < 1 || hours > 24) { setFormError('会话有效期须为 1–24 小时的整数'); return }
    if (config.enabled && !config.app_key.trim()) { setFormError('启用免登须填写 AppKey'); return }
    const appChanged = config.app_key.trim() !== data?.app_key
    if (config.enabled && !config.app_secret.trim() && (appChanged || !data?.has_app_secret)) { setFormError('请填写对应的 AppSecret'); return }
    if (!await confirm({ title: '保存钉钉应用配置', message: appChanged ? '更换 AppKey 将清除原绑定并要求所有员工重新审批，同时立即撤销旧会话。' : '配置变更将使旧钉钉小程序及 WebView 会话失效。普通 Web 登录不受影响。', confirmText: '保存', danger: true })) return
    await mutate('/config', { ...config, session_hours: hours }, () => setConfig(null))
  }
  function openApprove(binding: Binding) {
    setFormError('')
    setUsername(eligible.some(u => u.Username === binding.suggested_username) ? binding.suggested_username : '')
    setApprove(binding)
  }
  async function saveApproval() {
    if (!approve || !username || submitting.busy) return
    const account = eligible.find(u => u.Username === username)
    if (!account) { setFormError('请先选择一个可绑定的启用账号'); return }
    if (!await confirm({ title: '确认审批通过', message: '允许钉钉成员「' + (approve.name || approve.user_id) + '」继承运管账号「' + account.Username + '」的角色权限？', confirmText: '通过审批', danger: false })) return
    await mutate('/binding', { user_id: approve.user_id, revision: approve.revision, action: 'approve', username }, () => setApprove(null))
  }
  async function changeBinding(binding: Binding, action: 'reject' | 'revoke' | 'reopen') {
    const label = action === 'reject' ? '拒绝申请' : action === 'revoke' ? '撤销绑定' : '重新开放审批'
    const message = action === 'revoke' ? '撤销后该员工原生小程序及运管站 WebView 的会话将立即失效，重新启用账号也不会恢复钉钉授权。' : action === 'reject' ? '拒绝后该成员不能再次自动申请，除非管理员重新开放。' : '重新开放后仍然没有访问权限，必须再次审批通过。'
    if (!await confirm({ title: label, message, confirmText: label, danger: action !== 'reopen' })) return
    await mutate('/binding', { user_id: binding.user_id, revision: binding.revision, action })
  }
  async function rotate(grace: number) {
    const label = grace ? '平滑轮换' : '强制轮换'
    if (!await confirm({ title: label + '小程序签名密钥', message: grace ? '新会话使用新密钥；旧会话最多保留 30 分钟，不会延长其原有效期。' : '立即作废所有旧钉钉会话及待兑换 WebView 凭证。员工需重新免登；普通 Web 登录不受影响。', confirmText: label, danger: !grace })) return
    await mutate('/rotate', { grace_minutes: grace })
  }

  return <>
    <PageHeader title="钉钉应用管理" description="企业内部小程序免登、员工审批绑定、离职撤权与独立签名密钥管理。仅超级管理员可操作。" extra={<Btn disabled={remote.refreshing || submitting.busy} onClick={() => { void remote.reload(); void users.reload() }}>刷新</Btn>} />
    <ErrorBanner message={remote.error} onRetry={() => { void remote.reload() }} />
    {!data ? <Panel><Skeleton rows={5} /></Panel> : <>
      <div className="grid gap-3 md:grid-cols-3">
        {[['应用免登', data.enabled ? '已启用' : '未启用'], ['待审批', String(pending)], ['已绑定', String(approved)]].map(([label,value]) => <Panel key={label} bodyClassName="p-5"><div className="text-sm text-muted">{label}</div><div className="mt-2 text-2xl font-semibold">{value}</div></Panel>)}
      </div>
      <Panel title="应用配置" extra={<><Btn disabled={connectionSubmit.busy || submitting.busy || !data.app_key || !data.has_app_secret} onClick={() => { void checkConnection() }}>{connectionSubmit.busy ? '检测中…' : '测试钉钉连接'}</Btn><Btn variant="primary" disabled={submitting.busy} onClick={openConfig}>编辑配置</Btn></>} bodyClassName="space-y-3 p-5">
        <div className="grid gap-3 md:grid-cols-2">
          <div><div className="text-xs text-muted">AppKey / Client ID</div><div className="mt-1 break-all font-mono text-sm">{data.app_key || '未配置'}</div></div>
          <div><div className="text-xs text-muted">AppSecret</div><div className="mt-1">{data.has_app_secret ? '已加密保存 · 不可查看' : '未配置'}</div></div>
          <div><div className="text-xs text-muted">会话有效期</div><div className="mt-1">{data.session_hours} 小时</div></div>
        </div>
        <p className="text-sm text-muted">保存后在线生效，无须重启运管站；凭据和密钥由服务端加密保存。</p>
        {connection && <div className="rounded-lg border border-line p-3 text-sm"><div className={connection.state === 'ok' ? 'font-medium text-emerald-700' : 'font-medium text-rose-700'}>{connection.message}</div>{connection.upstream_http_status ? <div className="mt-1 text-xs text-muted">上游 HTTP {connection.upstream_http_status}</div> : null}</div>}
      </Panel>
      <Panel title="最近一次小程序免登诊断" bodyClassName="space-y-2 p-5">
        {data.last_login ? <><div className="text-sm font-medium">{data.last_login.message}</div><div className="text-xs text-muted">时间：{time(data.last_login.ts || 0)} · 阶段：{data.last_login.stage} · 状态：{data.last_login.code}{data.last_login.platform_code ? ' · 钉钉错误码 '+ data.last_login.platform_code : ''}{data.last_login.upstream_http_status ? ' · 上游 HTTP ' + data.last_login.upstream_http_status : ''}</div></> : <div className="text-sm text-muted">本次运管站进程尚未收到小程序免登请求。请在手机钉钉重新打开小程序，然后点击页面顶部刷新。如始终无记录，请检查小程序获取授权码、企业选择和 HTTP 可信域名。</div>}
        <p className="text-xs text-muted">仅展示最近一次服务端收到的免登结果，重启服务后清空；不记录授权码、Token 或密钥。</p>
      </Panel>
      <Panel title="员工绑定审批" bodyClassName="space-y-4 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2"><Segmented<Filter> ariaLabel="绑定状态" value={filter} options={FILTER} onChange={setFilter} /><span className="text-xs text-muted">共 {selected.length} 条</span></div>
        <ErrorBanner message={users.error} onRetry={() => { void users.reload() }} />
        <p className="text-sm text-muted">员工打开钉钉小程序后自动提交真实身份申请；选择已有运管账号审批。一个运管账号只能绑定一个生效的钉钉身份。</p>
        {!selected.length ? <div className="rounded-lg border border-line p-8 text-center text-sm text-muted">暂无{filter === 'all' ? '' : LABEL[filter]}记录</div> : <div className="grid gap-3 xl:grid-cols-2">
          {selected.map(binding => <div key={binding.user_id} className="min-w-0 rounded-lg border border-line p-4">
            <div className="flex items-start justify-between gap-3"><div className="min-w-0"><div className="break-all font-semibold">{binding.name || '钉钉成员'}</div><div className="mt-1 break-all font-mono text-xs text-muted">UserID: {binding.user_id}</div>{binding.union_id && <div className="mt-1 break-all font-mono text-xs text-muted">UnionID: {binding.union_id}</div>}</div><span className={'shrink-0 rounded-full px-2.5 py-1 text-xs ' + (binding.state === 'approved' ? 'bg-emerald-50 text-emerald-700' : binding.state === 'pending' ? 'bg-amber-50 text-amber-800' : 'bg-slate-100 text-slate-600')}>{LABEL[binding.state]}</span></div>
            <div className="mt-3 space-y-1 text-sm text-muted">
              <div>申请时间：{time(binding.requested_at)}</div><div>更新时间：{time(binding.updated_at)}</div>
              {binding.username && <div>运管账号：<span className="text-ink">{binding.username}</span></div>}
              {binding.suggested_username && binding.state === 'pending' && <div>历史映射建议：{binding.suggested_username}（未授权）</div>}
              {binding.approved_by && <div>审批人：{binding.approved_by}</div>}
            </div>
            <div className="mt-4 flex flex-wrap gap-2">
              {binding.state === 'pending' && <><Btn size="sm" variant="primary" disabled={submitting.busy || !users.data} onClick={() => openApprove(binding)}>审批通过</Btn><Btn size="sm" variant="danger" disabled={submitting.busy} onClick={() => { void changeBinding(binding,'reject') }}>拒绝</Btn></>}
              {binding.state === 'approved' && <Btn size="sm" variant="danger" disabled={submitting.busy} onClick={() => { void changeBinding(binding,'revoke') }}>撤销绑定</Btn>}
              {(binding.state === 'rejected' || binding.state === 'revoked') && <Btn size="sm" disabled={submitting.busy} onClick={() => { void changeBinding(binding,'reopen') }}>重新开放审批</Btn>}
            </div>
          </div>)}
        </div>}
      </Panel>
      <Panel title="签名密钥与会话" bodyClassName="space-y-3 p-5">
        <div className="grid gap-3 md:grid-cols-3">
          <div><div className="text-xs text-muted">当前版本</div><div className="mt-1 font-semibold">V{data.key_version}</div></div>
          <div><div className="text-xs text-muted">密钥指纹（非密钥）</div><div className="mt-1 break-all font-mono text-sm">{data.key_fingerprint}</div></div>
          <div><div className="text-xs text-muted">旧密钥过渡截止</div><div className="mt-1">{time(data.previous_valid_until)}</div></div>
        </div>
        <p className="text-sm text-muted">首次启动已自动生成独立的 256 位随机签名密钥。轮换不影响普通 Web 登录。</p>
        <div className="flex flex-wrap gap-2"><Btn disabled={submitting.busy || data.previous_valid_until > Math.floor(Date.now()/1000)} onClick={() => { void rotate(30) }}>平滑轮换（30分钟）</Btn><Btn variant="danger" disabled={submitting.busy} onClick={() => { void rotate(0) }}>强制轮换</Btn></div>
      </Panel>
      <Panel title="最近管理审计（50条）" bodyClassName="divide-y divide-line px-4">
        {(data.audit ?? []).map((entry,i) => <div key={i} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-3 text-sm"><span className="text-muted">{time(entry.ts)}</span><span className="font-medium">{entry.actor}</span><span>{entry.action}</span><span className="min-w-0 break-all text-muted">{entry.detail}</span></div>)}
      </Panel>
    </>}
    {config && <Modal title="编辑钉钉应用配置" onClose={() => { if (!submitting.busy) setConfig(null) }} footer={<><Btn disabled={submitting.busy} onClick={() => setConfig(null)}>取消</Btn><Btn variant="primary" disabled={submitting.busy} onClick={() => { void saveConfig() }}>保存</Btn></>}>
      <div className="space-y-4"><ErrorBanner message={formError} /><Input label="AppKey" value={config.app_key} onChange={app_key => setConfig({ ...config, app_key })} disabled={submitting.busy} /><Input label="AppSecret" type="password" value={config.app_secret} onChange={app_secret => setConfig({ ...config, app_secret })} placeholder={data?.has_app_secret ? '留空保留原值（AppKey 不变时）' : '请输入 AppSecret'} disabled={submitting.busy} /><Input label="会话有效期（小时）" type="number" min={1} max={24} value={config.session_hours} onChange={session_hours => setConfig({ ...config, session_hours })} disabled={submitting.busy} /><Switch label="启用钉钉免登" checked={config.enabled} onChange={enabled => setConfig({ ...config, enabled })} disabled={submitting.busy} /></div>
    </Modal>}
    {approve && <Modal title="审批绑定申请" onClose={() => { if (!submitting.busy) setApprove(null) }} footer={<><Btn disabled={submitting.busy} onClick={() => setApprove(null)}>取消</Btn><Btn variant="primary" disabled={submitting.busy || !username} onClick={() => { void saveApproval() }}>审批通过</Btn></>}>
      <div className="space-y-4"><ErrorBanner message={formError} /><div className="break-all text-sm">钉钉成员：{approve.name || approve.user_id}<div className="mt-1 text-xs text-muted">{approve.user_id}</div></div><Select label="绑定已有运管账号" value={username} onChange={setUsername} disabled={submitting.busy} options={([['','请选择账号'], ...eligible.map(u => [u.Username, (u.RealName || u.Username) + '（' + u.Username + ' · ' + u.RoleName + '）'] as const)] as const)} /><p className="text-sm text-muted">审批通过后，该成员直接继承所选账号角色和权限。没有可选账号时，请先在用户管理中创建或启用账号。</p></div>
    </Modal>}
  </>
}
