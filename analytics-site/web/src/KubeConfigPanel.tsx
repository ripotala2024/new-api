import {useEffect,useState} from 'react'
type Obj=Record<string,any>
const inputClass='w-full rounded-lg border border-line bg-white px-3 py-2 text-sm disabled:bg-slate-50'
export default function KubeConfigPanel({api,post,reportError,toast,Panel,Btn,Badge,Modal,status,disabled,reloadRuntime}:any){
 const [view,setView]=useState<Obj|null>(null),[draft,setDraft]=useState<Record<string,string>>({}),[busy,setBusy]=useState(false)
 const [preview,setPreview]=useState<Obj|null>(null),[restart,setRestart]=useState(false),[expanded,setExpanded]=useState(false)
 const [group,setGroup]=useState('all'),[restartAccepted,setRestartAccepted]=useState(false)
 async function load(){
  setBusy(true)
  try{setView(await api('/admin/config/k3s'))}catch(e:any){reportError(e.message)}
  finally{setBusy(false)}
 }
 useEffect(()=>{void load()},[])
 const n=Object.keys(draft).length
 async function inspect(rollback=false){
  if(!view||busy||disabled)return
  const req={resource_version:view.resource_version,changes:rollback?{}:draft,rollback}
  setBusy(true)
  try{setPreview({req,result:await post('/admin/config/k3s',req)})}catch(e:any){reportError(e.message)}
  finally{setBusy(false)}
 }
 async function save(){
  if(!preview||busy||disabled)return
  setBusy(true)
  try{setView(await post('/admin/config/k3s',{...preview.req,confirm:true}));setDraft({});setPreview(null);toast('ConfigMap 已保存，重启后生效')}
  catch(e:any){reportError(e.message)}
  finally{setBusy(false)}
 }
 async function doRestart(){
  if(!view||busy||disabled||n)return
  setBusy(true)
  try{await post('/admin/config/k3s/restart',{resource_version:view.resource_version,confirm:true});setRestart(false);setRestartAccepted(true);toast('K3s 已接受重建请求，请稍后重新打开页面并登录')}
  catch(e:any){reportError(e.message)}
  finally{setBusy(false)}
 }
 if(!view)return null
 if(!view.enabled&&!view.reason)return null
 const sync=status?.sync||{},fields:Obj[]=view.fields||[]
 const canRestart=!busy&&!disabled&&!n&&!restartAccepted&&sync.paused&&!sync.running&&!sync.bulk_checkpoint&&!sync.pg_maintenance_hold
 const shown=fields.filter(row=>group==='all'||row.field.group===group)
 return <Panel title="K3s 部署配置与重启" extra={<Badge tone={view.error||!view.enabled?'warn':'good'}>{view.enabled&&!view.error?'已连接':'未就绪'}</Badge>}>
 <div className="p-5 space-y-3">
  {(!view.enabled||view.error)?<><p className="text-sm text-muted">{view.error||view.reason}。请使用部署目录的 config-access 权限升级入口，核对专用 ServiceAccount。</p><Btn disabled={busy} onClick={load}>重新检测</Btn></>:<>
  <p className="text-xs text-muted">命名空间 {view.namespace} · ConfigMap {view.name} · Pod {view.pod}</p>
  <p className="text-xs leading-5 text-muted">日常热更新仍使用上方运行配置；本区只修改部署白名单。保存后所改参数由 ConfigMap 接管，旧 Portal 覆盖值保留但不再生效，需重建 Pod。回退可恢复此前的锁定状态。不管理密钥、镜像、挂载、来源身份或鉴权地址。</p>
  <div className="flex flex-wrap gap-2 items-center"><Badge tone={view.restart_required?'warn':'good'}>{view.restart_required?'存在待重启变更':'部署配置已核对'}</Badge><Btn disabled={busy||!!n} onClick={load}>刷新</Btn><Btn disabled={busy} onClick={()=>setExpanded(!expanded)}>{expanded?'收起部署参数':'编辑部署参数'}</Btn><Btn primary disabled={!canRestart} onClick={()=>setRestart(true)}>重启分析站</Btn></div>
  {!sync.paused&&<p className="text-xs text-muted">重启前请暂停普通同步，等待所有后台任务结束。</p>}
  {restartAccepted&&<p role="status" className="text-sm">重建请求已接受，重新打开页面核对版本及实际生效值；这不代表新 Pod 已就绪。</p>}
  {expanded&&<><label className="flex gap-2 items-center text-sm">分类 <select value={group} onChange={e=>setGroup(e.target.value)} className="border border-line rounded p-2">{[['all','全部'],['deployment','部署环境'],['sync','同步'],['cache','缓存'],['resources','资源'],['backup','备份'],['api','对客 API'],['display','金额']].map(([k,v])=><option key={k} value={k}>{v}</option>)}</select></label>
  <div className="divide-y divide-line">{shown.map(row=>{const f=row.field,value=draft[f.key]??row.value;const change=(v:string)=>setDraft(old=>{const next={...old};if(v===row.value)delete next[f.key];else next[f.key]=v;return next})
   return <div key={f.key} className="grid gap-3 py-3 md:grid-cols-2"><div><b className="text-sm">{f.label}</b><code className="block text-xs text-muted break-all">{f.key}</code><p className="text-xs text-muted">当前生效：{row.active||'（空）'} · {row.locked?'部署锁定':'允许 Portal 覆盖'}{row.portal_override?' · 存在 Portal 覆盖':''}</p></div><div>{f.kind==='choice'?<select aria-label={'K3s '+f.label} className={inputClass} disabled={busy||disabled||!row.editable} value={value} onChange={e=>change(e.target.value)}>{f.choices.map((v:string)=><option key={v} value={v}>{v==='1'?'开启':v==='0'?'关闭':v}</option>)}</select>:<input aria-label={'K3s '+f.label} className={inputClass} type={f.kind==='integer'||f.kind==='decimal'?'number':'text'} min={f.min} max={f.max||undefined} step={f.kind==='decimal'?'any':1} disabled={busy||disabled||!row.editable} value={value} onChange={e=>change(e.target.value)}/>}<p className="text-xs text-muted">ConfigMap：{row.value||'（空）'} {row.pending?' · 待重启':''}</p></div></div>
  })}</div><div className="flex gap-2 flex-wrap"><Btn disabled={busy||!n} onClick={()=>setDraft({})}>放弃修改</Btn><Btn primary disabled={busy||disabled||!n} onClick={()=>inspect()}>预览并保存（{n}）</Btn><Btn disabled={busy||disabled||!!n||!view.history?.length} onClick={()=>inspect(true)}>预览回退上一变更</Btn></div></>}
  {!!view.history?.length&&<details className="text-xs text-muted"><summary>最近部署变更（{view.history.length}）</summary>{view.history.map((h:Obj,i:number)=><p className="py-1" key={i}>{new Date(h.at*1000).toLocaleString('zh-CN')} · {Object.keys(h.after).filter(k=>k!=='ANALYTICS_CONFIG_LOCKED').join('、')}</p>)}</details>}
  </>}
 </div>
 {preview&&<Modal title="确认 K3s 配置变更" onClose={()=>!busy&&setPreview(null)}><div className="space-y-3 text-sm"><p>保存后将由部署配置接管修改项，重启后生效。请核对差异及锁定状态。</p><div className="max-h-72 overflow-auto">{Object.entries(preview.result.change.after).map(([k,v])=><div className="py-2 border-b border-line break-all" key={k}><b>{k}</b><p>{preview.result.change.before[k]||'（空）'} → {String(v)||'（空）'}</p></div>)}</div><div className="flex justify-end gap-2"><Btn disabled={busy} onClick={()=>setPreview(null)}>取消</Btn><Btn primary disabled={busy||disabled} onClick={save}>确认保存</Btn></div></div></Modal>}
 {restart&&<Modal title="确认重建本应用 Pod" onClose={()=>!busy&&setRestart(false)}><div className="space-y-3 text-sm"><p>仅正常删除当前 {view.pod}，由 StatefulSet 重建。管理端和已切流对客接口会短暂中断。同步、账单、备份和维护任务必须结束。</p><p>重启后需重新登录；若配置导致启动失败，请在 Kuboard 回退 ConfigMap。启动暂停策略以新配置为准。</p><div className="flex justify-end gap-2"><Btn disabled={busy} onClick={()=>setRestart(false)}>取消</Btn><Btn danger disabled={!canRestart} onClick={doRestart}>确认重启</Btn></div></div></Modal>}
 </Panel>
}
