import React,{useEffect,useRef,useState} from 'react'

type Metrics={visible_pct?:number|null;dead_rows?:number|null;last_vacuum?:number|null;last_analyze?:number|null;request_id_stats?:boolean|null}
type RecordView={id:string;target_host?:string;target_port?:number;target_database?:string;target_system_identifier?:string;target_environment?:string;action:string;state:string;phase:string;source_site:string;source_identity:string;target_fingerprint?:string;database?:string;started_at:number;finished_at?:number;reviewed_at?:number;cancel_requested:boolean;vacuum_complete:boolean;analyze_complete:boolean;before?:Metrics;after?:Metrics;error?:string}
type View={enabled:boolean;secure_entry_ready?:boolean;origin?:string;transport?:string;allow_source_role?:boolean;hold:boolean;active?:boolean;audit_failed?:boolean;records:RecordView[]}
const actions:Record<string,string>={'vacuum-analyze':'普通 VACUUM → 定向 ANALYZE（推荐组合）',vacuum:'仅普通 VACUUM',analyze:'仅定向 ANALYZE request_id'}
const phases:Record<string,string>={preflight:'检查绑定来源',authorization:'连接独立维护身份',preflight_complete:'预检完成',vacuum:'普通 VACUUM',analyze:'定向 ANALYZE',verify:'维护后核验',done:'已完成'}
const states:Record<string,string>={running:'执行中',success:'完成并核验',failed:'失败 / 待核验',canceled:'已请求取消 / 待核验',interrupted:'服务中断 / 待核验'}
const errors:Record<string,string>={
 PG_MAINTENANCE_SOURCE_UNAVAILABLE:'当前只读来源连接失败',
 PG_MAINTENANCE_TARGET_INVALID:'目标不是符合条件的 PG 15+ 可写主库及普通 logs 表',
 PG_MAINTENANCE_SOURCE_CHANGED:'维护连接与当前来源不一致，或执行期间目标发生变化',
 PG_MAINTENANCE_TARGET_MISMATCH:'输入的目标连接参数或独立 PG 实例标识不匹配，未执行维护',
 PG_MAINTENANCE_SYSTEM_ID_UNAVAILABLE:'当前账号无法核验 PG 实例标识，请由 PG 管理员补齐只读函数权限；维护锁不会被释放',
 PG_MAINTENANCE_REVIEW_ID_MISSING:'历史任务缺少原始实例标识或指纹，无法在线解除维护锁，请核对原始审计及 PG 状态',
 PG_MAINTENANCE_ROLE_INSUFFICIENT:'维护账号权限、request_id 列统计或活动统计可见性不足',
 PG_MAINTENANCE_DIRECT_CONNECTION_REQUIRED:'需要直接 PG 会话，不支持事务级连接池代理',
 PG_MAINTENANCE_SEPARATE_ROLE_REQUIRED:'需独立维护账号',
 PG_MAINTENANCE_VERIFIED_TLS_REQUIRED:'PG TLS 证书及主机名未得到验证',
 PG_MAINTENANCE_LOGIN_FAILED:'独立维护账号连接失败',
 PG_MAINTENANCE_NOT_QUIET:'存在活跃事务、其他维护会话或冲突锁，未开始下一步',
 PG_MAINTENANCE_LOCK_BUSY:'其他分析站维护任务占用协作锁',
 PG_MAINTENANCE_WRITE_SESSION_FAILED:'无法建立维护写会话',
 PG_MAINTENANCE_VACUUM_UNCONFIRMED:'VACUUM 未确认完整成功，不会继续 ANALYZE',
 PG_MAINTENANCE_ANALYZE_UNCONFIRMED:'ANALYZE 未确认完整成功',
 PG_MAINTENANCE_VERIFY_FAILED:'维护后核验未通过，请人工检查实际结果',
 PG_MAINTENANCE_RESTARTED:'服务重启导致原任务中断，必须检查残留 PG 后端',
 PG_MAINTENANCE_TIMEOUT:'维护任务超过总时限',
 PG_MAINTENANCE_CANCELED:'已取消或中断；不能据此保证 PG 后端立即退出',
 PG_MAINTENANCE_AUDIT_FAILED:'审计写入失败，维护锁保留'
}
const stamp=(n?:number|null)=>n?new Date(n*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const n=(v?:number|null)=>v==null?'未知':v.toLocaleString('zh-CN',{maximumFractionDigits:2})
const stats=(v?:boolean|null)=>v==null?'未知':v?'存在':'缺失'
const elapsed=(r:RecordView)=>Math.max(0,(r.finished_at||Math.floor(Date.now()/1000))-r.started_at)
export default function PGMaintenancePanel({status,report,api,reload,refreshHealth,onOpenRuntime,Panel,Btn,Badge,toast}:any){
 const [view,setView]=useState<View|null>(null),[action,setAction]=useState('vacuum-analyze'),[user,setUser]=useState(''),[password,setPassword]=useState(''),[confirmation,setConfirmation]=useState('')
 const [host,setHost]=useState(''),[port,setPort]=useState('5432'),[database,setDatabase]=useState(''),[systemID,setSystemID]=useState(''),[environment,setEnvironment]=useState('')
 const [stopped,setStopped]=useState(false),[backup,setBackup]=useState(false),[space,setSpace]=useState(false),[review,setReview]=useState(''),[reviewed,setReviewed]=useState(false)
 const [busy,setBusy]=useState(false),[error,setError]=useState('')
 const alive=useRef(true),reading=useRef(false),posting=useRef(false)
 async function load(){
  if(reading.current)return
  reading.current=true
  try{const v=await api('/admin/pg-maintenance');if(alive.current)setView(v)}
  catch(e:any){if(alive.current)setError(e.message||'无法读取维护状态')}
  finally{reading.current=false}
 }
 useEffect(()=>{alive.current=true;void load();return()=>{alive.current=false}},[])
 useEffect(()=>{if(!view?.active)return;const timer=setInterval(()=>void load(),2000);return()=>clearInterval(timer)},[view?.active])
 const latest=view?.records?.[0],site=report?.source_site||latest?.source_site||''
 const secure=view?.secure_entry_ready===true&&!!view?.origin&&window.location.protocol==='https:'&&window.isSecureContext&&window.location.origin===view.origin
 const formEnabled=view?.enabled===true&&!view.hold&&!view.audit_failed&&!busy
 const credentialsEnabled=formEnabled&&secure
 const sync=status?.sync
 const paused=sync?.paused===true&&sync?.running===false&&!sync?.bulk_checkpoint&&!sync?.pg_maintenance_hold
 const sourceOK=report?.connected===true&&!report?.refresh_deferred&&!!report?.source_identity&&report?.sections?.identity?.data?.in_recovery===false
 const ready=!!view?.enabled&&secure&&paused&&sourceOK&&!view?.hold&&!view?.audit_failed&&!busy&&!!user.trim()&&!!password&&!!host.trim()&&/^[1-9][0-9]{0,4}$/.test(port)&&Number(port)<=65535&&!!database.trim()&&/^[1-9][0-9]{0,19}$/.test(systemID)&&['test','production'].includes(environment)&&stopped&&backup&&space&&confirmation==='MAINTAIN '+site
 async function command(path:string,body:any){
  return api(path,{method:'POST',body:JSON.stringify(body)})
 }
 async function start(){
  if(!ready||posting.current)return
  const target=host.trim()+':'+port+'/'+database.trim()
  const targetEnvironment=environment==='production'?'生产':'测试'
  if(!window.confirm(`确认执行 PostgreSQL 维护？\n\n环境（人工核对）：${targetEnvironment}\n来源站点：${site}\n目标：${target}\n实例标识：${systemID.trim()}\n操作：${actions[action]}\n\n确定后才会提交任务；取消不会发出请求。`))return
  posting.current=true;setBusy(true);setError('')
  const body={action,source_identity:report.source_identity,target_host:host.trim(),target_port:Number(port),target_database:database.trim(),target_system_identifier:systemID.trim(),target_environment:environment,confirmation,username:user.trim(),password,stopped,backup_verified:backup,disk_wal_verified:space}
  setPassword('');setConfirmation('');setStopped(false);setBackup(false);setSpace(false);setSystemID('');setEnvironment('')
  try{
   const record=await command('/admin/pg-maintenance/start',body)
   if(alive.current){setView(old=>old?{...old,active:true,hold:true,records:[record,...old.records].slice(0,30)}:old);toast('维护任务已接受，等待服务端预检')}
   await reload?.()
  }catch(e:any){if(alive.current)setError(e.message||'维护任务提交结果未知，请先刷新状态')}
  finally{body.password='';posting.current=false;if(alive.current){setBusy(false);void load()}}
 }
 async function operate(kind:'cancel'|'review'){
  if(!latest||posting.current||busy)return
  posting.current=true;setBusy(true);setError('')
  try{
   await command('/admin/pg-maintenance/'+kind,kind==='cancel'?{id:latest.id}:{id:latest.id,confirmation:review})
   if(alive.current){setReview('');setReviewed(false);toast(kind==='cancel'?'已请求取消，仍须确认 PG 后端退出':'维护锁已解除，普通同步仍保持暂停')}
   await reload?.()
   if(kind==='review')await refreshHealth?.()
  }catch(e:any){if(alive.current)setError(e.message)}
  finally{posting.current=false;if(alive.current){setBusy(false);void load()}}
 }
 async function pause(){
  if(posting.current||busy)return
  posting.current=true;setBusy(true);setError('')
  try{await command('/admin/sync',{action:'pause'});await reload?.();toast('已请求暂停分析站同步，请等待当前轮次结束')}
  catch(e:any){if(alive.current)setError(e.message)}
  finally{posting.current=false;if(alive.current)setBusy(false)}
 }
 return <div className="space-y-4" data-testid="pg-maintenance-panel">
  <Panel title="停服维护执行" extra={<div className="flex items-center gap-2"><Badge tone={view?.enabled?'warn':'neutral'}>{view?.enabled?'可用 · 执行需授权':view?'已禁用':'读取中'}</Badge><Btn onClick={()=>void load()}>刷新状态</Btn></div>}>
   <div className="space-y-4 p-5">
    <p className="text-sm leading-6 text-muted">仅允许已验证的普通 VACUUM 与定向 ANALYZE。使用一次性任务凭据、当前绑定的数据源及独立维护连接，不保存密码、不接收任意 SQL、不创建 PG 角色。先停业务流量、写入与定时任务，不停止 PostgreSQL 本身。</p>
    {error&&<p role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-700">{error}</p>}
    {view?.audit_failed&&<p role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-700">审计落盘失败。停止进一步操作，检查稳定配置卷，重启后核对审计与实际 PG 状态；不要删除维护锁。</p>}
    {!view&&<p className="text-sm text-muted">读取维护状态…</p>}
    {view&&!view.enabled&&<div className="rounded border border-line bg-slate-50 p-3 text-xs leading-6 text-muted">在线维护功能已被部署方禁用，或当前不支持维护。仍可使用只读诊断和复制 SQL/原专项脚本；不会因为查看页面而获得 PG 写权限。</div>}
    {view?.enabled&&!secure&&<p role="alert" className="rounded bg-amber-50 p-3 text-sm text-amber-900">当前可查看诊断和维护记录，但不能提交维护凭据。请通过独立 HTTPS 管理入口 {view.origin||'（尚未配置 ANALYTICS_PG_MAINTENANCE_ORIGIN）'} 登录，并启用安全 Cookie。</p>}
    {view?.transport==='trusted-private-network'&&<p className="rounded bg-amber-50 p-3 text-xs text-amber-900">部署方已选择可信隔离 PG 网络例外，可能没有验证 PG TLS 证书。仅在已确认网络隔离的环境使用。</p>}
    {view?.hold&&<div className="rounded bg-amber-50 p-3 text-sm text-amber-900">PG 维护锁已生效。任务结束后仍须人工核验，不会自动恢复普通同步。</div>}
    {view?.enabled&&!secure&&<div className="rounded-lg border border-amber-200 bg-amber-50 p-4 text-sm leading-6 text-amber-950">
     <div className="font-semibold">执行入口尚未就绪：先配置 HTTPS 管理入口</div><div className="mt-2 space-y-1 rounded border border-amber-200 bg-white p-3 text-xs"><div>当前浏览器地址：<code>{window.location.origin}</code></div><div>配置的维护 Origin：<code>{view.origin||'未设置'}</code></div><div>安全上下文：{window.location.protocol==='https:'&&window.isSecureContext?'通过':'未通过（需 HTTPS）'}；服务端安全入口配置：{view.secure_entry_ready?'已就绪':'未就绪'}</div>{view.origin&&view.origin.startsWith('https://')&&view.origin!==window.location.origin&&<a className="font-medium text-accent underline" href={view.origin}>打开已配置的 HTTPS 管理入口</a>}</div>
     <p className="mt-1 text-xs">当前页面仍可查看检测和历史记录，但执行表单会保持不可编辑。安全门禁通过后，目标环境、目标 PG 参数、system_identifier 和本次独立维护账号才会在这里临时填写；不要把目标地址、system_identifier 或真实密码预置到环境变量。</p><p className="mt-2 text-xs">同时确认 <code>ANALYTICS_PG_MAINTENANCE_ENABLED=1</code>（默认值）；设为 <code>0</code> 只关闭在线写维护，不影响只读诊断。</p>
     <div className="mt-3 flex flex-wrap gap-2"><Btn onClick={onOpenRuntime}>去运行配置查看变量</Btn></div><div className="mt-3 grid gap-2 text-xs md:grid-cols-3"><div className="rounded border border-amber-200 bg-white p-2"><code>ANALYTICS_PG_MAINTENANCE_ORIGIN</code><p className="mt-1 text-muted">设置为浏览器实际访问的 HTTPS 地址，例如 <code>https://analytics.example.invalid</code>。</p></div><div className="rounded border border-amber-200 bg-white p-2"><code>ANALYTICS_PG_MAINTENANCE_TRANSPORT</code><p className="mt-1 text-muted">生产建议 <code>verify-full</code>；可信隔离私网例外才使用 <code>trusted-private-network</code>。</p></div><div className="rounded border border-amber-200 bg-white p-2"><code>ANALYTICS_INSECURE_HTTP</code><p className="mt-1 text-muted">保持 <code>0</code>。HTTP 3004 仅用于只读诊断，不能提交维护凭据。</p></div></div>
     <ol className="mt-3 list-decimal space-y-1 pl-5 text-xs"><li>在 analytics-site 的 Deployment/Secret（或等效部署配置）设置上面三个安全入口变量，并确认维护开关为 1（共四项部署配置），替换示例域名。</li><li>让受信 Nginx/Kuboard 入口终止 TLS，并把内部 Service 的直接访问限制为可信网络；转发时保留 <code>X-Forwarded-Proto: https</code>。</li><li>重启 analytics-site，再从同一个 HTTPS Origin 打开本页并刷新状态。若仍显示不可编辑，检查浏览器地址、Origin 和 Secure Cookie 是否一致。</li></ol>
    </div>}
    {view?.enabled&&!view.hold&&<div className="space-y-4">
     <div className="flex flex-wrap items-center gap-3 text-sm"><Badge tone={paused?'good':'warn'}>{paused?'分析站同步已暂停且无断点':'需暂停同步并等待任务结束'}</Badge><Btn disabled={busy||paused||!!sync?.running||!!sync?.bulk_checkpoint} onClick={pause}>暂停分析站同步</Btn><span className="text-xs text-muted">不等同于 New API 停服。</span></div>
     <div className="grid gap-3 md:grid-cols-2">
      <label className="flex flex-col gap-1 text-sm md:col-span-2">维护项目<select aria-label="维护项目" className="rounded-lg border border-line bg-white p-2.5" value={action} onChange={e=>setAction(e.target.value)}>{Object.entries(actions).map(([key,label])=><option key={key} value={key}>{label}</option>)}</select></label>
      <label className="flex flex-col gap-1 text-sm">目标环境（人工声明）<select aria-label="目标环境" value={environment} disabled={!formEnabled} onChange={e=>setEnvironment(e.target.value)} className="rounded-lg border border-line bg-white p-2.5"><option value="">请选择实际环境</option><option value="test">隔离测试环境</option><option value="production">生产环境 · 已停服审批</option></select></label>
      <label className="flex flex-col gap-1 text-sm">目标 PG 主机<input aria-label="目标 PG 主机" value={host} disabled={!formEnabled} onChange={e=>setHost(e.target.value)} placeholder="独立核对的主机名 / IP" className="rounded-lg border border-line p-2.5"/></label>
      <label className="flex flex-col gap-1 text-sm">目标 PG 端口<input aria-label="目标 PG 端口" value={port} inputMode="numeric" disabled={!formEnabled} onChange={e=>setPort(e.target.value)} className="rounded-lg border border-line p-2.5"/></label>
      <label className="flex flex-col gap-1 text-sm">目标数据库<input aria-label="目标数据库" value={database} disabled={!formEnabled} onChange={e=>setDatabase(e.target.value)} placeholder="实际数据库名称" className="rounded-lg border border-line p-2.5"/></label>
      <label className="flex flex-col gap-1 text-sm md:col-span-2">独立核验的 PG system_identifier<input aria-label="PG system_identifier" value={systemID} inputMode="numeric" disabled={!formEnabled} onChange={e=>setSystemID(e.target.value)} className="rounded-lg border border-line p-2.5"/><span className="text-xs leading-5 text-muted">请从已独立确认的目标 PG 管理终端运行 <code>SELECT system_identifier::text FROM pg_catalog.pg_control_system();</code> 获取。手工填写的地址只用于核验，服务端不会连接任意新地址；mirror 不代表非生产。</span></label>
      <label className="flex flex-col gap-1 text-sm">{view?.allow_source_role?'本次维护账号（测试环境可与来源相同）':'独立维护账号'}<input aria-label="独立维护账号" className="rounded-lg border border-line p-2.5" value={user} autoComplete="off" disabled={!credentialsEnabled} onChange={e=>setUser(e.target.value)}/></label>
      <label className="flex flex-col gap-1 text-sm">本次维护密码<input aria-label="本次维护密码" type="password" autoComplete="new-password" className="rounded-lg border border-line p-2.5" value={password} disabled={!credentialsEnabled} onChange={e=>setPassword(e.target.value)}/></label>
     </div>
     {!secure&&<p className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-5 text-amber-950">目标环境、主机、端口、数据库和 system_identifier 可以先填写，便于交接核对。独立维护账号、密码和确认串只会在配置好的 HTTPS Origin 下启用；请先按上方提示配置四项部署变量并重启 analytics-site。</p>}
     <div className="rounded-lg border border-line p-3 text-sm">目标：{site||'未知'} · {report?.sections?.identity?.data?.database||'未知'}<p className="mt-1 break-all text-xs text-muted">{report?.source_identity||'请先完成 PG 健康检测'}</p></div>
     <div className="space-y-2 rounded border border-amber-200 bg-amber-50 p-3 text-sm">
      <label className="flex items-start gap-2"><input className="mt-1" type="checkbox" disabled={!formEnabled} checked={stopped} onChange={e=>setStopped(e.target.checked)}/>已在外部停 New API 流量、写库任务及其他占用 PG 的任务。</label>
      <label className="flex items-start gap-2"><input className="mt-1" type="checkbox" disabled={!formEnabled} checked={backup} onChange={e=>setBackup(e.target.checked)}/>已备份 PG 并核实可恢复方案及维护窗口。</label>
      <label className="flex items-start gap-2"><input className="mt-1" type="checkbox" disabled={!formEnabled} checked={space} onChange={e=>setSpace(e.target.checked)}/>已人工核对 PG 宿主磁盘、WAL 与资源余量。</label>
     </div>
     <label className="flex flex-col gap-1 text-sm">输入确认串 <code>{'MAINTAIN '+site}</code><input aria-label="维护确认串" value={confirmation} disabled={!credentialsEnabled} onChange={e=>setConfirmation(e.target.value)} className="rounded-lg border border-line p-2.5"/></label>
     <div className="flex flex-wrap items-center justify-between gap-2"><p className="text-xs text-muted">普通 VACUUM 最长 30 分钟，ANALYZE 最长 90 秒。无物理 I/O 硬限速保证。</p><Btn primary disabled={!ready} onClick={start}>执行停服维护</Btn></div>{!ready&&<p className="text-xs leading-5 text-amber-800">尚未满足：{[!secure?'HTTPS 安全入口':null,!paused?'同步暂停、无活动任务与断点':null,!sourceOK?'当前只读来源检测':null,view?.hold||view?.audit_failed?'维护锁 / 审计状态':null,!user.trim()||!password?'临时维护凭据':null,!host.trim()||!database.trim()||!/^[1-9][0-9]{0,4}$/.test(port)||Number(port)>65535||!/^[1-9][0-9]{0,19}$/.test(systemID)||!['test','production'].includes(environment)?'完整独立目标参数':null,!stopped||!backup||!space?'停服、备份和空间确认':null,confirmation!=='MAINTAIN '+site?'确认串':null,busy?'当前请求处理中':null].filter(Boolean).join('；')||'刷新状态后再试'}</p>}
    </div>}
   </div>
  </Panel>
  {latest&&<Panel title="最近维护任务" extra={<Badge tone={latest.state==='success'?'good':'warn'}>{latest.cancel_requested&&view?.active?'取消请求已发送':states[latest.state]||latest.state}</Badge>}>
   <div className="space-y-4 p-5">
    <div className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4"><div>任务<div className="mt-1 font-medium">{actions[latest.action]||latest.action}</div></div><div>执行阶段<div className="mt-1 font-medium">{phases[latest.phase]||latest.phase}</div></div><div>开始时间<div className="mt-1 font-medium">{stamp(latest.started_at)}</div></div><div>耗时<div className="mt-1 font-medium">{elapsed(latest)} 秒</div></div></div>
    <div className="flex flex-wrap items-center gap-2"><Badge tone={latest.vacuum_complete?'good':'neutral'}>VACUUM {latest.vacuum_complete?'已确认完成':latest.action==='analyze'?'不适用':'未确认'}</Badge><Badge tone={latest.analyze_complete?'good':'neutral'}>ANALYZE {latest.analyze_complete?'已确认完成':latest.action==='vacuum'?'不适用':'未确认'}</Badge></div>
    <p className="text-xs text-muted">数据库：{latest.database||latest.target_database||'待核对'} · 来源：{latest.source_site} · 任务 ID：{latest.id}。{latest.target_host&&<span> 核验目标：{latest.target_host}:{latest.target_port} · {latest.target_environment==='production'?'人工声明生产':'人工声明测试'} · 实例标识 {latest.target_system_identifier}。</span>}执行时仅轮询本地状态，不重复发起 PG 扫描；没有可靠总进度时不显示百分比。</p>
    {latest.error&&<p role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-700">{errors[latest.error]||latest.error}</p>}
    {!!view?.active&&<div className="space-y-2"><Btn danger disabled={!secure||busy||latest.cancel_requested} onClick={()=>operate('cancel')}>请求取消维护</Btn><p className="text-xs text-muted">取消不会回滚已提交统计或可见性变化，也不保证 PG 后端立即退出。</p></div>}
    <div className="overflow-auto"><table><thead><tr><th>核验指标</th><th>维护前</th><th>维护后</th></tr></thead><tbody>
     <tr><td>可见页比例</td><td>{n(latest.before?.visible_pct)}{latest.before?.visible_pct!=null?'%':''}</td><td>{n(latest.after?.visible_pct)}{latest.after?.visible_pct!=null?'%':''}</td></tr>
     <tr><td>死元组估计</td><td>{n(latest.before?.dead_rows)}</td><td>{n(latest.after?.dead_rows)}</td></tr>
     <tr><td>最后普通 VACUUM</td><td>{stamp(latest.before?.last_vacuum)}</td><td>{stamp(latest.after?.last_vacuum)}</td></tr>
     <tr><td>最后 ANALYZE</td><td>{stamp(latest.before?.last_analyze)}</td><td>{stamp(latest.after?.last_analyze)}</td></tr>
     <tr><td>request_id 列统计</td><td>{stats(latest.before?.request_id_stats)}</td><td>{stats(latest.after?.request_id_stats)}</td></tr>
    </tbody></table></div>
    {view?.hold&&!view.active&&<div className="space-y-3 rounded border border-amber-200 bg-amber-50 p-3 text-sm"><b>人工核验与解除维护锁</b><p className="text-xs leading-5 text-muted">在独立 PG 管理会话检查维护结果、残留事务和实际后端；取消/失败时可能存在部分进展。服务端须重新匹配原记录的 system_identifier、数据库/表指纹，并确认维护后端及协作锁均已退出。任一无法确认均保留维护锁。解除后仍需手动恢复普通同步和 New API。</p><label className="flex items-start gap-2"><input type="checkbox" checked={reviewed} onChange={e=>setReviewed(e.target.checked)}/>已核对维护结果及残留会话，允许解除分析站维护锁。</label><label className="flex flex-col gap-1">输入 <code>{'REVIEW '+latest.source_site}</code><input aria-label="核验确认串" value={review} onChange={e=>setReview(e.target.value)} className="rounded border border-line p-2"/></label><Btn disabled={!secure||busy||view.audit_failed||!reviewed||review!=='REVIEW '+latest.source_site} onClick={()=>operate('review')}>核验并解除维护锁</Btn></div>}
   </div>
  </Panel>}
  <Panel title="维护审计记录"><div className="overflow-auto"><table><thead><tr><th>操作</th><th>结果</th><th>开始 / 结束</th><th>人工核验</th></tr></thead><tbody>{(view?.records||[]).map(r=><tr key={r.id}><td>{actions[r.action]||r.action}<div className="text-xs text-muted">{r.source_site}</div></td><td>{states[r.state]||r.state}</td><td>{stamp(r.started_at)}<div className="text-xs text-muted">{stamp(r.finished_at)}</div></td><td>{stamp(r.reviewed_at)}</td></tr>)}</tbody></table></div><p className="px-5 py-3 text-xs text-muted">最近 30 次；独立稳定配置卷保存，记录来源、时间、阶段和结果，不记录账号密码。Portal 使用共享管理员身份，不能区分具体操作人员。</p></Panel>
 </div>
}
