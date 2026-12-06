import {useEffect,useRef,useState} from 'react'
import {formatBytes,formatCPUQuota} from './ResourceDiagnostics'
import EmbedConfigPanel,{embedKeys,type EmbedStatus} from './EmbedConfigPanel'

type Field={key:string;group:string;label:string;apply:string;kind:string;secret:boolean;min?:number;max?:number;choices?:string[];hint?:string;value?:string;active_value?:string;configured:boolean;active_configured:boolean;source:string;locked:boolean;pending:boolean;editable:boolean;legacy?:boolean;storage?:string;configmap_value?:string;portal_override?:boolean}
type View={embed?:EmbedStatus;version:number;active_version:number;restart_required:boolean;encrypted:boolean;broken:boolean;directory:string;fields:Field[];history:{version:number;at:number}[];k3s?:{enabled:boolean;error?:string;namespace?:string;name?:string;pod?:string;resource_version?:string;history?:{at:number;before:Record<string,string>;after:Record<string,string>}[]}}
type Change={key:string;label:string;from:string;to:string;apply:string;secret:boolean}
type Draft=Record<string,string|null>
type Preview={version:number;storage?:string;restart_required:boolean;changes:Change[];active_changes:Change[];tests_required:string[]}
type Edit={expected_version:number;changes?:Draft;restore_version?:number;kube_resource_version?:string;kube_rollback?:boolean}
const groups=[['source','数据源'],['sync','同步策略'],['resources','资源预算'],['cache','缓存与预热'],['backup','备份与对象存储'],['api','对客 API'],['auth','鉴权与集成'],['display','金额显示'],['deployment','部署环境']]
const sourceText:Record<string,string>={default:'内置默认',environment:'环境变量 / Secret',portal:'Portal 持久化',deployment:'部署锁定',configmap:'K3s ConfigMap'}
const modeText:Record<string,string>={hot:'保存后生效（无需重启）',restart:'保存后重启分析站',initial:'仅新仓库首次初始化',deployment:'部署修改后重启分析站'}
const locationText:Record<string,string>={default:'程序内置默认值',environment:'Deployment / Secret / Compose .env',portal:'本页保存的运行配置卷',deployment:'Deployment / ConfigMap / Secret / Compose .env',configmap:'本应用 ConfigMap'}
// Only visibility changes; the backend remains the authority for edits.
const commonKeys=new Set(['MIRROR_PG_DSN','SYNC_INTERVAL_SECONDS','IO_BYTES_PER_SEC','START_PAUSED','RESOURCE_STRATEGY','DUCKDB_MEMORY_MB','DUCKDB_THREADS','DUCKDB_SPILL_MB','REDIS_URL','REDIS_NAMESPACE','AUTO_WARM_ENABLED','HISTORY_WARM_DAYS','HISTORY_CACHE_TTL_SECONDS','ROLLING_CACHE_TTL_SECONDS','SELF_CACHE_TTL_SECONDS','BACKUP_TARGET','BACKUP_LOCAL_DIR','BACKUP_S3_ENDPOINT','BACKUP_S3_BUCKET','BACKUP_S3_PREFIX','BACKUP_S3_REGION','BACKUP_S3_ACCESS_KEY','BACKUP_S3_SECRET_KEY','BACKUP_S3_PATH_STYLE','CUSTOMER_API_ENABLED','CUSTOMER_API_AUTH_ORIGIN','CUSTOMER_API_SOURCE_FROM','CUSTOMER_API_MAX_LAG_SECONDS','ADMIN_PASSWORD','EMBED_SKEY_SECRET','EMBED_PARENT_ORIGIN','CURRENCY_RATE','QUOTA_PER_UNIT'].map(k=>'ANALYTICS_'+k))
const scopeText:Record<string,string>={'embed-source-replay':'来源 PG 鉴权字段与 Redis 防重放检查通过；真实管理员换票仍需从运管站验证','syntax-and-budget':'配置格式和预算检查通过','readonly-inventory':'只读 PG 连接与表权限检查通过','redis-ping':'Redis PING 成功','bucket-list':'COS/S3 Bucket 列表读取成功（未测试写入）','directory-exists':'本地目录存在（未测试写入）',disabled:'当前未启用备份'}
const stamp=(n:number)=>n?new Date(n*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'初始版本'
const customerSwitch='ANALYTICS_CUSTOMER_API_ENABLED'
const switchText:Record<string,string>={'1':'启用','0':'关闭'}
const legacySwitches=new Set(['ANALYTICS_SELF_RANKING_ENABLED','ANALYTICS_LOG_COMPAT_ENABLED'])
// 全局 td 不换行且不在 Tailwind layer 中，长地址和接口状态需要内联覆盖。
const wrapCell={whiteSpace:'normal'} as const
function fieldValue(v:string|undefined,key?:string){
 if(key===customerSwitch)return v===''?'沿用旧部署配置':switchText[v??'']??'—'
 if(key&&legacySwitches.has(key)&&v&&switchText[v])return switchText[v]
 return v===''?'（空）':v??'—'
}

export default function RuntimeConfigCenter({status,api,post,reload,reportError,toast,Panel,Btn,Badge,Modal}:any){
 const [view,setView]=useState<View|null>(null),[group,setGroup]=useState('sync'),[advanced,setAdvanced]=useState(false),[draft,setDraft]=useState<Draft>({}),[busy,setBusy]=useState(false),[error,setError]=useState(''),[testResult,setTestResult]=useState('')
 const [preview,setPreview]=useState<{request:Edit;result:Preview}|null>(null),[replacing,setReplacing]=useState<Record<string,boolean>>({})
 const [restartConfirm,setRestartConfirm]=useState(false)
 const alive=useRef(true)
 const dirty=Object.keys(draft).length
 useEffect(()=>{alive.current=true;void load();return()=>{alive.current=false}},[])
 async function load(){
  setBusy(true);setError('')
  try{const result=await api('/admin/config');if(alive.current)setView(result)}
  catch(e:any){if(alive.current)setError(e.message||'无法读取配置中心')}
  finally{if(alive.current)setBusy(false)}
 }
 function change(f:Field,v:string){
  setTestResult('')
  setDraft(old=>{const next={...old};if(!f.secret&&v===f.value)delete next[f.key];else next[f.key]=v;return next})
 }
 function remove(key:string){
  setDraft(old=>{const next={...old};delete next[key];return next})
  setReplacing(old=>({...old,[key]:false}));setTestResult('')
 }
 function reset(f:Field){setDraft(old=>({...old,[f.key]:null}));setReplacing(old=>({...old,[f.key]:false}));setTestResult('')}
 async function inspect(revision?:number,kubeRollback=false){
  if(!view||busy)return
  const request:Edit=kubeRollback?{expected_version:view.version,kube_rollback:true,kube_resource_version:view.k3s?.resource_version}:revision===undefined?{expected_version:view.version,changes:{...draft},kube_resource_version:view.k3s?.resource_version}:{expected_version:view.version,restore_version:revision}
  if(revision===undefined&&!dirty&&!kubeRollback)return
  setBusy(true);setError('')
  try{const result=await post('/admin/config/preview',request);if(alive.current)setPreview({request,result})}
  catch(e:any){setError(e.message);reportError(e.message)}
  finally{setBusy(false)}
 }
 async function test(testGroup=group){
  if(!view||busy)return
  setBusy(true);setError('');setTestResult('')
  try{const r=await post('/admin/config/test',{expected_version:view.version,changes:{...draft},kube_resource_version:view.k3s?.resource_version,test_group:testGroup});setTestResult(scopeText[r.scope]||'检查通过')}
  catch(e:any){setError(e.message)}
  finally{setBusy(false)}
 }
 async function save(){
  if(!preview||busy)return
  setBusy(true);setError('')
  try{
   const r=await api('/admin/config',{method:'PUT',body:JSON.stringify({...preview.request,confirm:true})})
   if(!alive.current)return
   setView(r);setDraft({});setReplacing({});setPreview(null);setTestResult('');await reload()
   toast(r.restart_required?'配置已保存，等待重启分析站':'配置已保存并生效')
  }catch(e:any){setError(e.message);reportError(e.message)}
  finally{setBusy(false)}
 }
 async function restart(){
  if(!view?.k3s?.resource_version||busy)return
  setBusy(true)
  try{await post('/admin/config/k3s/restart',{resource_version:view.k3s.resource_version,confirm:true});setRestartConfirm(false);toast('K3s 已接受重启请求，请重新打开页面登录')}
  catch(e:any){reportError(e.message)}finally{setBusy(false)}
 }
 if(!view)return <Panel title="系统配置中心"><div className="space-y-3 p-5 text-sm text-muted">{busy?'读取配置…':error||'暂时无法读取配置'}<div><Btn onClick={load} disabled={busy}>重试</Btn></div></div></Panel>
 const disabled=busy||!!preview||view.broken
 const effectiveBudget=status?.customer_api?.admin_effective_budget||status?.duckdb
 const groupFields=view.fields.filter(f=>f.group===group)
 const shownFields=groupFields.filter(f=>!embedKeys.includes(f.key)&& (group==='deployment'||advanced||commonKeys.has(f.key)||f.legacy||f.pending||Object.prototype.hasOwnProperty.call(draft,f.key)||replacing[f.key]))
 const pendingFields=view.fields.filter(f=>f.pending)
 const stores=new Set(Object.keys(draft).map(k=>view.fields.find(f=>f.key===k)?.storage==='configmap'?'configmap':'portal'))
 const mixed=stores.size>1
 return <div className="space-y-4" data-testid="runtime-config-center">
  <Panel title="系统配置中心" extra={<div className="flex flex-wrap items-center gap-2"><Badge tone={view.restart_required?'warn':'good'}>{view.restart_required?'已保存 · 待重启':'当前配置已生效'}</Badge><Btn disabled={busy||!!dirty||!!preview} onClick={load}>刷新</Btn></div>}>
   <div className="grid gap-4 px-5 py-4 text-sm sm:grid-cols-3"><div><span className="text-xs text-muted">当前生效版本</span><div className="mt-1 font-semibold">v{view.active_version}</div></div><div><span className="text-xs text-muted">已保存版本</span><div className="mt-1 font-semibold">v{view.version}</div></div><div><span className="text-xs text-muted">配置存储</span><div className="mt-1 font-semibold">{view.encrypted?'AES-256-GCM 加密':'仅允许非密钥配置写入'}</div></div></div>
   {view.k3s&&<div className="mx-5 mb-3 flex flex-wrap items-center gap-3 rounded border border-line p-3 text-sm"><Badge tone={view.k3s.error||!view.k3s.enabled?'warn':'good'}>{view.k3s.enabled&&!view.k3s.error?'K3s 已连接':'K3s 未就绪'}</Badge><span className="text-xs text-muted">{view.k3s.error||[view.k3s.namespace,view.k3s.name].filter(Boolean).join(' / ')}</span><div className="ml-auto flex gap-2"><Btn disabled={disabled||!!dirty} onClick={load}>检查连接</Btn><Btn disabled={disabled||!!dirty||!!view.k3s.error||!view.k3s.resource_version||status?.sync?.paused!==true||!!status?.sync?.running||!!status?.sync?.bulk_checkpoint} onClick={()=>setRestartConfirm(true)}>重启分析站</Btn></div></div>}
   {mixed&&<p className="mx-5 mb-3 text-xs text-amber-800">草稿包含 ConfigMap 和本地安全配置两类存储。为避免跨存储部分提交，请先撤销其中一类，再分别保存。</p>}
   {!view.encrypted&&<div className="mx-5 mb-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs leading-5 text-amber-900">未设置配置加密主密钥：PG/Redis DSN、COS AKSK、密码和 SKey 只能在部署 Secret 中修改；注入 ANALYTICS_CONFIG_MASTER_KEY 并重启后可在线更换。</div>}
   {view.restart_required&&<div className="mx-5 mb-4 rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900">存在 {pendingFields.length} 项待生效配置。请在确认同步和维护任务结束后重启 analytics-site；当前进程继续使用原配置，不会自动停止 New API。<div className="mt-2 flex flex-wrap gap-2">{pendingFields.map(f=><button type="button" key={f.key} className="rounded border border-amber-300 px-2 py-1 text-xs" onClick={()=>{setGroup(f.group);setAdvanced(true)}}>{f.label}</button>)}</div></div>}
   {/* 教学说明默认折叠，只保留状态提示常驻，避免设置页过于密集。 */}
   <details className="mx-5 mb-4 rounded-lg border border-slate-200 bg-slate-50 text-xs leading-5 text-slate-700">
    <summary className="cursor-pointer select-none px-3 py-2 text-sm font-medium text-ink">使用说明：配置来源、生效方式与部署项</summary>
    <div className="space-y-2 border-t border-slate-200 px-3 pb-3 pt-2">
     <p>配置目录：<code className="break-all">{view.directory}</code>。运行配置独立于数据仓库，备份恢复不会覆盖本机参数。环境变量作为初始化默认值；部署锁定值优先。</p>
     <p className="font-semibold text-ink">每项参数在所属分类中统一编辑；后端决定保存位置。K3s 白名单写入 ConfigMap，热更新项直接生效，其他项重启生效。</p>
     <div className="grid gap-2 md:grid-cols-3">
      <div><b>环境变量 / Secret</b><p>在 analytics-site 的 Deployment、Secret 或等效部署配置里改。页面只显示当前值，不会把 Secret 回显；改完必须重启 analytics-site，重启后再刷新本页。</p><p className="text-muted">位置：{locationText.environment}</p></div>
      <div><b>Portal 持久化</b><p>可以直接在本页修改。<b>安全热更新</b>保存后立即进入当前进程；<b>重启生效</b>会先保存为待生效，确认任务结束后再重启。</p><p className="text-muted">位置：{locationText.portal}</p></div>
      <div><b>部署锁定 / 仅首次初始化</b><p>K3s 白名单可从当前页面编辑；其他部署保护项只能从部署层修改。仅首次初始化项只在首次启动读取。页面中的配置项 key 就是对应的环境变量名，可直接在部署清单或 Secret 中搜索；部署锁定项以部署为准；其他项目可被 Portal 保存值覆盖。</p><p className="text-muted">位置：{locationText.deployment}</p></div>
     </div>
     <p className="text-muted">专用账号模式的 PG 维护密码仅在确认框临时输入；共用 root 模式复用已配置的来源凭据。环境变量通常需要重启，Portal 变更是否需要重启以每项右侧“生效方式”徽标为准。</p><p className="text-muted">PG 在线维护只由部署项 <code>ANALYTICS_PG_MAINTENANCE_ENABLED</code> 控制：需要维护时设为 <code>1</code> 并重启 analytics-site，成功后入口保持开启，下一次提交重新评估。</p>
    </div>
   </details>
   {view.broken&&<div role="alert" className="mx-5 mb-4 text-sm text-red-700">配置落盘状态需要重新核实，请检查磁盘后重启分析站。</div>}
  </Panel>
  <div className="grid items-start gap-4 lg:grid-cols-[190px_minmax(0,1fr)]">
   <nav aria-label="配置分类" className="flex flex-wrap gap-1.5 rounded-xl border border-line bg-white p-2 lg:flex-col">
    {groups.map(([key,label])=>{const count=view.fields.filter(f=>f.group===key&&Object.prototype.hasOwnProperty.call(draft,f.key)).length;return <button key={key} type="button" aria-current={group===key?'page':undefined} onClick={()=>{setGroup(key);setTestResult('')}} className={'flex items-center justify-between gap-2 rounded-lg px-3 py-2.5 text-left text-sm '+(group===key?'bg-teal-50 font-semibold text-accent':'text-muted hover:bg-slate-50')}>{label}{count>0&&<span className="rounded bg-teal-100 px-1.5 text-xs text-accent">{count}</span>}</button>})}
   </nav>
   <Panel title={groups.find(x=>x[0]===group)?.[1]} extra={<div className="flex items-center gap-2">{group!=='deployment'&&<Btn disabled={disabled||mixed} onClick={()=>test()}>{['source','cache','backup'].includes(group)?'测试连接':'检查配置'}</Btn>}{dirty>0&&<Btn primary disabled={disabled||mixed} onClick={()=>inspect()}>预览并保存（{dirty}）</Btn>}</div>}>
    {group==='resources'&&<div className="grid gap-3 border-b border-line bg-slate-50 px-5 py-3 text-xs sm:grid-cols-3"><div>实际 CPU 硬上限 <b>{formatCPUQuota(status?.resource?.sample?.cpu_max)}</b></div><div>实际内存硬上限 <b>{formatBytes(status?.resource?.sample?.memory_max,true)}</b></div><div>当前运行配置上限 <b>{status?.engine_budget_limits?.max_configured_memory_mb??"—"} MB / {status?.engine_budget_limits?.max_configured_threads??"—"} 线程</b></div><div>管理端普通任务预算 <b>{status?.memory_recovery?.admission_blocked?'资源压力 · 暂缓':(status?.memory_recovery?.next_admin_read_budget?.memory_mb??effectiveBudget?.memory_mb??effectiveBudget?.memory_limit_mb??'—')+' MB'}</b></div></div>}
    {group==='deployment'&&<div className="border-b border-line bg-slate-50 px-5 py-3 text-xs leading-6 text-muted">容器 CPU：{formatCPUQuota(status?.resource?.sample?.cpu_max)} · 容器内存：{formatBytes(status?.resource?.sample?.memory_max,true)} · 活动数据目录：<code className="break-all">{status?.storage?.path||'—'}</code><details className="mt-1"><summary className="cursor-pointer select-none font-medium text-accent">如何修改部署项</summary><div className="mt-1 space-y-1"><p>硬资源、宿主 I/O、数据卷、模式和切流安全确认由部署层管理，不在 Portal 赋权。</p><p>在 Deployment、ConfigMap、Secret 或 Compose 的 <code>.env</code> 中按页面显示的变量名修改，然后重新创建或重启 analytics-site。安全白名单参数可在本页修改，其他保护项仅展示。</p><p>PG 维护执行重点查看 <code>ANALYTICS_PG_MAINTENANCE_ENABLED</code>、<code>ANALYTICS_PG_MAINTENANCE_ORIGIN</code>、<code>ANALYTICS_PG_MAINTENANCE_TRANSPORT</code> 和 <code>ANALYTICS_INSECURE_HTTP</code>，四项必须与实际 HTTPS 入口一致。</p></div></details></div>}
    {error&&<p role="alert" className="mx-5 mt-4 rounded bg-red-50 p-3 text-sm text-red-700">{error}</p>}
    {testResult&&<p role="status" className="mx-5 mt-4 rounded bg-teal-50 p-3 text-sm text-teal-800">{testResult}</p>}
    {group!=='deployment'&&<div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-3 text-sm"><span className="text-muted">显示 {shownFields.length} / {groupFields.length} 项 · 草稿与待生效项始终可见</span><label className="flex items-center gap-2"><input type="checkbox" checked={advanced} onChange={e=>setAdvanced(e.target.checked)}/>显示高级参数</label></div>}
    {group==='auth'&&<EmbedConfigPanel view={view} disabled={disabled||dirty>0} onTest={()=>test('embed')} Btn={Btn} Badge={Badge}/>}
    <div className="divide-y divide-line px-5">
     {shownFields.map(f=>{
      const has=Object.prototype.hasOwnProperty.call(draft,f.key),value=has?draft[f.key]:f.value??'',isReset=has&&value===null
      return <section key={f.key} className="grid gap-3 py-4 md:grid-cols-[minmax(180px,1fr)_minmax(0,1.3fr)]">
       <div className="space-y-1.5"><div className="flex flex-wrap items-center gap-2"><div className="text-sm font-medium">{f.label}</div><button type="button" className="text-[11px] font-medium text-accent hover:underline" onClick={()=>void navigator.clipboard?.writeText(f.key)}>复制变量名</button></div><code className="block break-all text-[10px] text-muted">{f.key}</code><div className="flex flex-wrap gap-1"><span title={'配置位置：'+(locationText[f.source]||f.source)}><Badge>{sourceText[f.source]||f.source}</Badge></span><Badge tone={f.apply==='restart'?'warn':'neutral'}>{modeText[f.apply]}</Badge>{f.pending&&<Badge tone="warn">待生效</Badge>}</div>{f.hint&&<p className="text-xs leading-5 text-muted">{f.hint}</p>}{f.portal_override&&<p className="text-xs text-amber-800">仍使用已有 Portal 覆盖值；保存或迁移后由 ConfigMap 接管。部署值：{f.configmap_value}</p>}</div>
       <div className="space-y-2 min-w-0">
        <div className="text-xs text-muted">当前生效：{f.secret?(f.active_configured?'已配置 · 不回显':'未配置'):fieldValue(f.active_value,f.key)}{f.pending&&<span className="ml-2 text-amber-800">保存值：{f.secret?(f.configured?'已配置 · 不回显':'未配置'):fieldValue(f.value,f.key)}</span>}</div>
        {f.legacy&&!has?<p className="rounded border border-amber-200 bg-amber-50 p-2 text-xs leading-5 text-amber-900">旧版独立配置，只读。仅在「启用对客 API」为「沿用旧部署配置」时生效；新取值请改用上方统一设置。{f.source==='portal'?'可清除这项旧版 Portal 值。':f.source==='default'?'':'来自部署配置；迁移到统一设置后可从部署清单删除。'}</p>:!f.editable&&!has&&!replacing[f.key]?<p className="rounded border border-line bg-slate-50 p-2 text-xs text-muted">{f.locked?'当前部署保护或授权不可用，请检查配置来源。':f.secret?'不可在线编辑：请检查配置加密主密钥或部署锁定。':'当前不可在线编辑，请检查配置状态。'}</p>:isReset?<div className="rounded-lg border border-line bg-slate-50 p-2 text-xs text-muted">保存后恢复部署值或内置默认值</div>:f.secret?
          <div className="flex flex-wrap items-center gap-2">
           {replacing[f.key]||has?<input type="password" autoComplete="new-password" aria-label={f.label} disabled={disabled||!f.editable} className="min-w-0 flex-1 rounded-lg border border-line px-3 py-2.5 text-sm" value={has?value??'':''} placeholder="输入新值（不会回显旧值）" onChange={e=>change(f,e.target.value)}/>:<div className="min-w-0 flex-1 rounded-lg border border-line bg-slate-50 px-3 py-2.5 text-sm text-muted">{f.configured?'••••••••（已配置）':'未配置'}</div>}
           {f.editable&&!replacing[f.key]&&!has&&<Btn disabled={disabled} onClick={()=>setReplacing(old=>({...old,[f.key]:true}))}>更换</Btn>}
          </div>:f.kind==='choice'?<select aria-label={f.label} value={value??''} disabled={disabled||!f.editable} onChange={e=>change(f,e.target.value)} className="w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-50">{f.key===customerSwitch&&value===''&&<option value="" disabled>沿用旧部署配置</option>}{(f.choices||[]).map(v=><option key={v} value={v}>{f.key==='ANALYTICS_RESOURCE_STRATEGY'?({stable:'稳定优先（推荐）',balanced:'均衡模式',performance:'性能优先'} as Record<string,string>)[v]||v:v==='0'?'0 · 关闭':v==='1'?'1 · 启用':v}</option>)}</select>:
          <input aria-label={f.label} type={f.kind==='integer'||f.kind==='decimal'?'number':'text'} min={f.kind==='integer'?f.min:undefined} max={f.max??undefined} step={f.kind==='decimal'?'any':f.kind==='integer'?1:undefined} value={value??''} onChange={e=>change(f,e.target.value)} disabled={disabled||!f.editable} className="w-full rounded-lg border border-line px-3 py-2.5 text-sm disabled:bg-slate-50"/>}
        {f.key==='ANALYTICS_DUCKDB_MEMORY_MB'&&<p className="text-xs text-muted">按已保存的对客通道预留，当前容器可配置上限：{f.max??'—'} MB。变更对客开关或资源规格后重新读取。</p>}
        <div className="flex flex-wrap items-center gap-2">{f.editable&&!isReset&&f.storage!=='configmap'&&<button type="button" disabled={disabled} className="text-xs font-medium text-accent disabled:opacity-50" onClick={()=>reset(f)}>{f.legacy?'清除旧版 Portal 值':'恢复部署默认'}</button>}{f.storage==='configmap'&&f.portal_override&&f.editable&&!has&&<button type="button" disabled={disabled} className="text-xs font-medium text-accent" onClick={()=>setDraft(old=>({...old,[f.key]:f.value??''}))}>将当前保存值迁移到 ConfigMap</button>}{(has||replacing[f.key])&&<button type="button" disabled={disabled} className="text-xs text-muted" onClick={()=>remove(f.key)}>撤销本次修改</button>}{has&&<Badge tone="warn">未保存</Badge>}</div>
       </div>
      </section>
     })}
     {!shownFields.length&&<div className="py-6 text-sm text-muted">本分类没有常用参数，请打开“显示高级参数”。</div>}
    </div>
    {dirty>0&&<div className="flex flex-wrap items-center justify-between gap-2 border-t border-line p-4"><span className="text-xs text-muted">共 {dirty} 项未保存，跨分类保留草稿。</span><div className="flex gap-2"><Btn disabled={disabled} onClick={()=>{setDraft({});setReplacing({});setTestResult('')}}>放弃修改</Btn><Btn primary disabled={disabled||mixed} onClick={()=>inspect()}>预览并保存</Btn></div></div>}
   </Panel>
  </div>
  <Panel title="配置历史与回退"><div className="overflow-auto"><table><thead><tr><th>历史版本</th><th>保存时间</th><th>操作</th></tr></thead><tbody>{view.history.map(r=><tr key={r.version}><td>v{r.version}</td><td>{stamp(r.at)}</td><td><Btn disabled={disabled||dirty>0} onClick={()=>inspect(r.version)}>预览回退</Btn></td></tr>)}</tbody></table></div><p className="px-5 py-3 text-xs text-muted">本地配置最近12个版本；K3s 参数由部署历史独立回退，密钥不回显。</p>{!!view.k3s?.history?.length&&<div className="border-t border-line p-4"><b className="text-sm">部署变更记录</b>{view.k3s.history.map((h,i)=><div key={i} className="flex justify-between items-center gap-2 py-2 text-xs"><span>{stamp(h.at)} · {Object.keys(h.after).filter(k=>k!=='ANALYTICS_CONFIG_LOCKED').join('、')}</span>{i===0&&<Btn disabled={disabled||dirty>0||!!view.k3s?.error} onClick={()=>inspect(undefined,true)}>预览回退</Btn>}</div>)}</div>}</Panel>
  {restartConfirm&&<Modal title="确认重启分析站" onClose={()=>!busy&&setRestartConfirm(false)}><div className="space-y-3 text-sm"><p>只重建当前分析站 Pod，管理端及已切流接口会短暂中断。请确认同步已暂停、后台任务已结束。</p><div className="flex justify-end gap-2"><Btn disabled={busy} onClick={()=>setRestartConfirm(false)}>取消</Btn><Btn danger disabled={busy} onClick={restart}>确认重启</Btn></div></div></Modal>}
  {preview&&<Modal title="确认配置变更" onClose={()=>{if(!busy)setPreview(null)}} wide><div className="space-y-4">
   <p className="text-sm text-muted">{preview.result.restart_required?'本组包含重启项，全部保存为待生效配置，不会部分热更新。':'本组可在安全计算边界热更新；有写任务或断点时拒绝保存。'}</p>
   {preview.result.storage==='configmap'&&<p className="text-xs text-muted">保存位置：本应用 ConfigMap；已存在的同名 Portal 覆盖值将不再生效。部署历史保留回退依据。</p>}
   {!!preview.result.tests_required.length&&<p className="rounded bg-slate-50 p-3 text-xs leading-5 text-muted">保存前将再次检查：{preview.result.tests_required.map(g=>groups.find(x=>x[0]===g)?.[1]||g).join('、')}。</p>}
   <div className="overflow-auto"><table><thead><tr><th>配置项</th><th>当前运行值</th><th>保存后目标值</th><th>生效方式</th></tr></thead><tbody>{preview.result.active_changes.map(d=><tr key={d.key}><td>{d.label}</td><td className="max-w-[240px] break-words text-muted" style={wrapCell}>{fieldValue(d.from,d.key)}</td><td className="max-w-[240px] break-words text-accent" style={wrapCell}>{fieldValue(d.to,d.key)}</td><td>{modeText[d.apply]}</td></tr>)}</tbody></table></div>
   {!preview.result.active_changes.length&&<p className="text-xs text-muted">有效值未变化，仅更新配置来源或取消已保存的待生效设置。</p>}
   {error&&<p role="alert" className="text-sm text-red-700">{error}</p>}
   <div className="flex justify-end gap-2"><Btn disabled={busy} onClick={()=>setPreview(null)}>返回修改</Btn><Btn primary disabled={busy} onClick={save}>{busy?'正在校验并保存…':'确认保存'}</Btn></div>
  </div></Modal>}
 </div>
}
