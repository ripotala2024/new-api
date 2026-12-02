import {useEffect,useState} from 'react'

const secretKey='ANALYTICS_EMBED_SKEY_SECRET',originKey='ANALYTICS_EMBED_PARENT_ORIGIN'
export const embedKeys=[secretKey,originKey]
export type EmbedStatus={active_enabled:boolean;saved_enabled:boolean;active_origin:string;saved_origin:string;locked:boolean;shadowed_override?:boolean;encrypted:boolean;secure_cookies:boolean;pending:boolean;last_accepted_at?:number}
type Draft=Record<string,string|null>
const owns=(o:Draft,k:string)=>Object.prototype.hasOwnProperty.call(o,k)
const stamp=(n?:number)=>n?new Date(n*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'本次启动尚无成功换票记录'
function newSecret(){
 if(!window.isSecureContext||!globalThis.crypto?.getRandomValues)throw Error('请使用 HTTPS 管理入口，或在本机执行 openssl rand -hex 32')
 return Array.from(globalThis.crypto.getRandomValues(new Uint8Array(32)),v=>v.toString(16).padStart(2,'0')).join('')
}

export default function EmbedConfigPanel({view,draft,disabled,updateDraft,onTest,Btn,Badge}:any){
 const key=view.fields.find((f:any)=>f.key===secretKey),origin=view.fields.find((f:any)=>f.key===originKey)
 const s:EmbedStatus|undefined=view.embed
 const [setup,setSetup]=useState(false),[showNew,setShowNew]=useState(false),[message,setMessage]=useState('')
 const hasSecret=owns(draft,secretKey),hasOrigin=owns(draft,originKey)
 const newKey=hasSecret?draft[secretKey]||'':''
 const targetOrigin=hasOrigin?draft[originKey]||'':origin?.value||''
 const targetKeyConfigured=hasSecret?newKey.length>0:!!key?.configured
 const savedEnabled=s?.saved_enabled??(!!key?.configured&&!!origin?.value)
 const activeEnabled=s?.active_enabled??(!!key?.active_configured&&!!origin?.active_value)
 const locked=!!(s?.locked||key?.locked||origin?.locked)
 const secure=s?.secure_cookies??true
 const editable=!!key?.editable&&!!origin?.editable&&view.encrypted&&!locked&&secure&&!disabled
 const enabled=setup||targetKeyConfigured||!!targetOrigin
 useEffect(()=>{setSetup(false);setShowNew(false);setMessage('')},[view.version])
 useEffect(()=>{if(!hasSecret){setShowNew(false)}},[hasSecret])
 if(!key||!origin)return null
 const patch=(changes:Draft)=>{setMessage('');updateDraft((old:Draft)=>({...old,...changes}))}
 const clear=()=>{updateDraft((old:Draft)=>{const next={...old};delete next[secretKey];delete next[originKey];return next});setSetup(false);setShowNew(false);setMessage('')}
 const toggle=(on:boolean)=>{
  if(on){clear();setSetup(true)}
  else{setSetup(false);setShowNew(false);patch({[secretKey]:'',[originKey]:''})}
 }
 const generate=()=>{try{patch({[secretKey]:newSecret()});setShowNew(false)}catch(e:any){setMessage(e.message)}}
 async function copy(){
  try{if(!navigator.clipboard)throw Error('clipboard unavailable');await navigator.clipboard.writeText(newKey);setMessage('新密钥已复制，请安全配置到运管站。')}
  catch{setMessage('无法访问剪贴板，可临时显示新密钥并手动复制。')}
 }
 const validOrigin=(()=>{try{const u=new URL(targetOrigin);return u.protocol==='https:'&&!!u.hostname&&!u.username&&!u.password&&!u.search&&!u.hash&&u.pathname==='/'&&!/[\s;,'"]/.test(targetOrigin)}catch{return false}})()
 const complete=!enabled||(validOrigin&&targetKeyConfigured&&(!hasSecret||new TextEncoder().encode(newKey).length>=32))
 return <section data-testid="embed-config-panel" className="mx-5 my-4 space-y-3 rounded-xl border border-line bg-slate-50 p-4 text-sm">
  <div className="flex flex-wrap items-center justify-between gap-2"><h3 className="font-semibold text-ink">嵌入会话配置</h3><Badge tone={activeEnabled?'good':'warn'}>{activeEnabled?'当前已启用':'当前未启用'}</Badge></div>
  <p className="text-xs leading-5 text-muted">仅供运管站超级管理员的只读运营页面。保存后重启分析站生效；关闭需要同时清空 Origin 与签名密钥。不会更改 Kubernetes Secret。</p>
  <div className="grid grid-cols-2 gap-3 rounded-lg border border-line bg-white p-3 text-xs">
   <div><div className="text-muted">已保存状态</div><b>{savedEnabled?'启用':'关闭'}{s?.pending||key.pending||origin.pending?' · 待重启':''}</b></div>
   <div><div className="text-muted">当前 HTTPS Origin</div><b className="break-all">{s?.active_origin||origin.active_value||'—'}</b></div>
   <div><div className="text-muted">当前签名密钥</div><b>{key.active_configured?'已配置 · 不回显':'未配置'}</b></div>
   <div><div className="text-muted">配置加密 / Cookie</div><b>{view.encrypted?'AES-256-GCM':'无加密主密钥'} / {secure?'Secure':'非安全模式'}</b></div>
  </div>
  {locked&&<div role="alert" className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-6 text-amber-900"><b>部署层已锁定嵌入配置。</b> 首次授权在线管理时，在 Kuboard 的本实例 ConfigMap 中编辑 <code className="break-all">ANALYTICS_CONFIG_LOCKED</code>，只移除以下两项（保留其他锁定项），保存并重启分析站：
   <code className="block break-all">{secretKey}</code><code className="block break-all">{originKey}</code>
   {view.k3s?.name&&<p>配置位置：{view.k3s.namespace} / {view.k3s.name}</p>}
   <p>默认空配置解除锁定后仍关闭；已有部署配置或本地保存的覆盖值可能在重启后生效。可由部署管理员重新锁定，重启后以部署值为准。</p>
   {s?.shadowed_override&&<p className="font-semibold">检测到被锁定遮蔽的历史 Portal 配置。请先由部署管理员核实覆盖值和启停状态，勿直接解除锁定；否则可能恢复旧值或导致配对校验失败。</p>}
  </div>}
  {!view.encrypted&&<p className="rounded border border-amber-200 bg-amber-50 p-2 text-xs text-amber-900">在线管理要求部署注入 ANALYTICS_CONFIG_MASTER_KEY。请保留已有主密钥；不要随意重新生成或替换。</p>}
  {!secure&&<p className="rounded border border-amber-200 bg-amber-50 p-2 text-xs text-amber-900">请确认两站均经 HTTPS 访问，并将部署项 ANALYTICS_INSECURE_HTTP 设为 0 后重启。</p>}
  <label className="flex items-center gap-2 font-medium"><input type="checkbox" aria-label="启用嵌入会话" checked={enabled} disabled={!editable} onChange={e=>toggle(e.target.checked)}/>启用嵌入会话</label>
  {enabled&&<div className="space-y-3">
   <label className="flex flex-col gap-1 text-xs text-muted">允许嵌入的运管站 HTTPS Origin<input aria-label="运管站 HTTPS Origin" className="w-full rounded border border-line bg-white px-3 py-2 text-sm" placeholder="https://ops.example.com" value={targetOrigin} disabled={!editable} onChange={e=>patch({[originKey]:e.target.value})}/></label>
   <div className="space-y-2"><label className="flex flex-col gap-1 text-xs text-muted">新 SKey 签名密钥<input aria-label="新 SKey 签名密钥" type={showNew?'text':'password'} autoComplete="new-password" spellCheck={false} className="w-full rounded border border-line bg-white px-3 py-2 text-sm" placeholder={key.configured?'留空保留已配置密钥（不回显）':'至少 32 字节专用密钥'} value={newKey} disabled={!editable} onChange={e=>{if(e.target.value){patch({[secretKey]:e.target.value})}else{updateDraft((old:Draft)=>{const next={...old};delete next[secretKey];return next})}}}/></label>
    <div className="flex flex-wrap gap-2"><Btn disabled={!editable} onClick={generate}>生成新密钥</Btn>{!!newKey&&<><Btn disabled={!editable} onClick={copy}>复制新密钥</Btn><Btn disabled={!editable} onClick={()=>setShowNew(v=>!v)}>{showNew?'隐藏新密钥':'显示新密钥'}</Btn></>}</div>
    <p className="text-xs leading-5 text-muted">新密钥只存在本页未保存草稿中；保存成功或放弃草稿后不再回显。运管站的 Secret 中设置相同的 OPS_ANALYTICS_EMBED_SKEY_SECRET，并配置 OPS_ANALYTICS_EMBED_URL 为本分析站 HTTPS Origin（不含路径）。</p>
   </div>
  </div>}
  {!enabled&&(hasSecret||hasOrigin)&&<p className="text-xs text-amber-800">本次将关闭嵌入；保存并重启后旧嵌入会话失效。</p>}
  {!complete&&<p className="text-xs text-amber-800">启用时必须同时具备有效的 HTTPS Origin 和至少 32 字节的签名密钥；后端会原子校验，不完整配置不会保存。</p>}
  <div className="flex flex-wrap gap-2"><Btn disabled={disabled||!complete||((hasOrigin||hasSecret)&&!editable)} onClick={onTest}>检查配置与 Redis 防重放</Btn>{(hasSecret||hasOrigin||setup)&&<Btn disabled={disabled} onClick={clear}>撤销嵌入修改</Btn>}</div>
  {message&&<p role="status" className="text-xs text-muted">{message}</p>}
  <div className="rounded-lg border border-line bg-white p-3 text-xs leading-6"><b>运管站真实换票状态</b><div>{activeEnabled?stamp(s?.last_accepted_at):'未启用'}</div><p className="text-muted">本地检查不向运管站发送密钥或发起 HTTP 请求。保存并重启两站后，从运管站打开运营页面；本次进程成功验签及 Redis 防重放后，刷新本设置可看到换票时间（不代表浏览器一定允许第三方 Cookie 或 iframe）。</p></div>
  <p className="text-xs text-muted">使用设置中心的「预览并保存」提交变更；原签名密钥不会出现在预览和历史中。</p>
 </section>
}
