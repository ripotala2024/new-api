import React,{useEffect,useRef,useState} from 'react'

type Metrics={visible_pct?:number|null;dead_rows?:number|null;last_vacuum?:number|null;last_analyze?:number|null;request_id_stats?:boolean|null}
type RecordView={id:string;action:string;state:string;phase:string;source_site:string;source_identity:string;target_fingerprint?:string;database?:string;started_at:number;finished_at?:number;reviewed_at?:number;cancel_requested:boolean;vacuum_complete:boolean;analyze_complete:boolean;before?:Metrics;after?:Metrics;error?:string}
type View={enabled:boolean;origin?:string;transport?:string;hold:boolean;active?:boolean;audit_failed?:boolean;records:RecordView[]}
const actions:Record<string,string>={'vacuum-analyze':'普通 VACUUM → 定向 ANALYZE（推荐组合）',vacuum:'仅普通 VACUUM',analyze:'仅定向 ANALYZE request_id'}
const phases:Record<string,string>={preflight:'检查绑定来源',authorization:'连接独立维护身份',preflight_complete:'预检完成',vacuum:'普通 VACUUM',analyze:'定向 ANALYZE',verify:'维护后核验',done:'已完成'}
const states:Record<string,string>={running:'执行中',success:'完成并核验',failed:'失败 / 待核验',canceled:'已请求取消 / 待核验',interrupted:'服务中断 / 待核验'}
const errors:Record<string,string>={
 PG_MAINTENANCE_SOURCE_UNAVAILABLE:'当前只读来源连接失败',
 PG_MAINTENANCE_TARGET_INVALID:'目标不是符合条件的 PG 15+ 可写主库及普通 logs 表',
 PG_MAINTENANCE_SOURCE_CHANGED:'维护连接与当前来源不一致，或执行期间目标发生变化',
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
export default function PGMaintenancePanel({status,report,api,reload,refreshHealth,Panel,Btn,Badge,toast}:any){
 const [view,setView]=useState<View|null>(null),[action,setAction]=useState('vacuum-analyze'),[user,setUser]=useState(''),[password,setPassword]=useState(''),[confirmation,setConfirmation]=useState('')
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
 const secure=!!view?.origin&&window.location.protocol==='https:'&&window.isSecureContext&&window.location.origin===view.origin
 const sync=status?.sync
 const paused=sync?.paused===true&&sync?.running===false&&!sync?.bulk_checkpoint&&!sync?.pg_maintenance_hold
 const sourceOK=report?.connected===true&&!!report?.source_identity&&report?.sections?.identity?.data?.in_recovery===false
 const ready=!!view?.enabled&&secure&&paused&&sourceOK&&!view?.hold&&!view?.audit_failed&&!busy&&!!user.trim()&&!!password&&stopped&&backup&&space&&confirmation==='MAINTAIN '+site
 async function command(path:string,body:any){
  return api(path,{method:'POST',body:JSON.stringify(body)})
 }
 async function start(){
  if(!ready||posting.current)return
  posting.current=true;setBusy(true);setError('')
  const body={action,source_identity:report.source_identity,confirmation,username:user.trim(),password,stopped,backup_verified:backup,disk_wal_verified:space}
  setPassword('');setConfirmation('');setStopped(false);setBackup(false);setSpace(false)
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
  <Panel title="停服维护执行" extra={<div className="flex items-center gap-2"><Badge tone={view?.enabled?'warn':'neutral'}>{view?.enabled?'部署已开启':'默认关闭'}</Badge><Btn onClick={()=>void load()}>刷新状态</Btn></div>}>
   <div className="space-y-4 p-5">
    <p className="text-sm leading-6 text-muted">仅允许已验证的普通 VACUUM 与定向 ANALYZE。使用一次性任务凭据、当前绑定的数据源及独立维护连接，不保存密码、不接收任意 SQL、不创建 PG 角色。先停业务流量、写入与定时任务，不停止 PostgreSQL 本身。</p>
    {error&&<p role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-700">{error}</p>}
    {view?.audit_failed&&<p role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-700">审计落盘失败。停止进一步操作，检查稳定配置卷，重启后核对审计与实际 PG 状态；不要删除维护锁。</p>}
    {!view&&<p className="text-sm text-muted">读取维护状态…</p>}
    {view&&!view.enabled&&<div className="rounded border border-line bg-slate-50 p-3 text-xs leading-6 text-muted">当前仍可使用只读诊断和复制 SQL/原专项脚本。在线执行需要运维在部署 Secret 中明确启用 <code>ANALYTICS_PG_MAINTENANCE_ENABLED=1</code> 并设置 <code>ANALYTICS_PG_MAINTENANCE_ORIGIN</code> 为独立 HTTPS 管理入口；不能在网页中自行提权。</div>}
    {view?.enabled&&!secure&&<p role="alert" className="rounded bg-amber-50 p-3 text-sm text-amber-900">请从已配置的 HTTPS 管理入口 {view.origin||'（未配置）'} 打开。当前地址禁止提交维护凭据。</p>}
    {view?.transport==='trusted-private-network'&&<p className="rounded bg-amber-50 p-3 text-xs text-amber-900">部署方已选择可信隔离 PG 网络例外，可能没有验证 PG TLS 证书。仅在已确认网络隔离的环境使用。</p>}
    {view?.hold&&<div className="rounded bg-amber-50 p-3 text-sm text-amber-900">PG 维护锁已生效。任务结束后仍须人工核验，不会自动恢复普通同步。</div>}
    {view?.enabled&&!view.hold&&<div className="space-y-4">
     <div className="flex flex-wrap items-center gap-3 text-sm"><Badge tone={paused?'good':'warn'}>{paused?'分析站同步已暂停且无断点':'需暂停同步并等待任务结束'}</Badge><Btn disabled={busy||paused||!!sync?.running||!!sync?.bulk_checkpoint} onClick={pause}>暂停分析站同步</Btn><span className="text-xs text-muted">不等同于 New API 停服。</span></div>
     <div className="grid gap-3 md:grid-cols-2">
      <label className="flex flex-col gap-1 text-sm md:col-span-2">维护项目<select aria-label="维护项目" className="rounded-lg border border-line bg-white p-2.5" value={action} onChange={e=>setAction(e.target.value)}>{Object.entries(actions).map(([key,label])=><option key={key} value={key}>{label}</option>)}</select></label>
      <label className="flex flex-col gap-1 text-sm">独立维护账号<input aria-label="独立维护账号" className="rounded-lg border border-line p-2.5" value={user} autoComplete="off" disabled={!secure||busy} onChange={e=>setUser(e.target.value)}/></label>
      <label className="flex flex-col gap-1 text-sm">本次维护密码<input aria-label="本次维护密码" type="password" autoComplete="new-password" className="rounded-lg border border-line p-2.5" value={password} disabled={!secure||busy} onChange={e=>setPassword(e.target.value)}/></label>
     </div>
     <div className="rounded-lg border border-line p-3 text-sm">目标：{site||'未知'} · {report?.sections?.identity?.data?.database||'未知'}<p className="mt-1 break-all text-xs text-muted">{report?.source_identity||'请先完成 PG 健康检测'}</p></div>
     <div className="space-y-2 rounded border border-amber-200 bg-amber-50 p-3 text-sm">
      <label className="flex items-start gap-2"><input className="mt-1" type="checkbox" checked={stopped} onChange={e=>setStopped(e.target.checked)}/>已在外部停 New API 流量、写库任务及其他占用 PG 的任务。</label>
      <label className="flex items-start gap-2"><input className="mt-1" type="checkbox" checked={backup} onChange={e=>setBackup(e.target.checked)}/>已备份 PG 并核实可恢复方案及维护窗口。</label>
      <label className="flex items-start gap-2"><input className="mt-1" type="checkbox" checked={space} onChange={e=>setSpace(e.target.checked)}/>已人工核对 PG 宿主磁盘、WAL 与资源余量。</label>
     </div>
     <label className="flex flex-col gap-1 text-sm">输入确认串 <code>{'MAINTAIN '+site}</code><input aria-label="维护确认串" value={confirmation} onChange={e=>setConfirmation(e.target.value)} className="rounded-lg border border-line p-2.5"/></label>
     <div className="flex flex-wrap items-center justify-between gap-2"><p className="text-xs text-muted">普通 VACUUM 最长 30 分钟，ANALYZE 最长 90 秒。无物理 I/O 硬限速保证。</p><Btn primary disabled={!ready} onClick={start}>执行停服维护</Btn></div>
    </div>}
   </div>
  </Panel>
  {latest&&<Panel title="最近维护任务" extra={<Badge tone={latest.state==='success'?'good':'warn'}>{latest.cancel_requested&&view?.active?'取消请求已发送':states[latest.state]||latest.state}</Badge>}>
   <div className="space-y-4 p-5">
    <div className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4"><div>任务<div className="mt-1 font-medium">{actions[latest.action]||latest.action}</div></div><div>执行阶段<div className="mt-1 font-medium">{phases[latest.phase]||latest.phase}</div></div><div>开始时间<div className="mt-1 font-medium">{stamp(latest.started_at)}</div></div><div>耗时<div className="mt-1 font-medium">{elapsed(latest)} 秒</div></div></div>
    <div className="flex flex-wrap items-center gap-2"><Badge tone={latest.vacuum_complete?'good':'neutral'}>VACUUM {latest.vacuum_complete?'已确认完成':latest.action==='analyze'?'不适用':'未确认'}</Badge><Badge tone={latest.analyze_complete?'good':'neutral'}>ANALYZE {latest.analyze_complete?'已确认完成':latest.action==='vacuum'?'不适用':'未确认'}</Badge></div>
    <p className="text-xs text-muted">数据库：{latest.database||'待核对'} · 来源：{latest.source_site} · 任务 ID：{latest.id}。执行时仅轮询本地状态，不重复发起 PG 扫描；没有可靠总进度时不显示百分比。</p>
    {latest.error&&<p role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-700">{errors[latest.error]||latest.error}</p>}
    {!!view?.active&&<div className="space-y-2"><Btn danger disabled={!secure||busy||latest.cancel_requested} onClick={()=>operate('cancel')}>请求取消维护</Btn><p className="text-xs text-muted">取消不会回滚已提交统计或可见性变化，也不保证 PG 后端立即退出。</p></div>}
    <div className="overflow-auto"><table><thead><tr><th>核验指标</th><th>维护前</th><th>维护后</th></tr></thead><tbody>
     <tr><td>可见页比例</td><td>{n(latest.before?.visible_pct)}{latest.before?.visible_pct!=null?'%':''}</td><td>{n(latest.after?.visible_pct)}{latest.after?.visible_pct!=null?'%':''}</td></tr>
     <tr><td>死元组估计</td><td>{n(latest.before?.dead_rows)}</td><td>{n(latest.after?.dead_rows)}</td></tr>
     <tr><td>最后普通 VACUUM</td><td>{stamp(latest.before?.last_vacuum)}</td><td>{stamp(latest.after?.last_vacuum)}</td></tr>
     <tr><td>最后 ANALYZE</td><td>{stamp(latest.before?.last_analyze)}</td><td>{stamp(latest.after?.last_analyze)}</td></tr>
     <tr><td>request_id 列统计</td><td>{stats(latest.before?.request_id_stats)}</td><td>{stats(latest.after?.request_id_stats)}</td></tr>
    </tbody></table></div>
    {view?.hold&&!view.active&&<div className="space-y-3 rounded border border-amber-200 bg-amber-50 p-3 text-sm"><b>人工核验与解除维护锁</b><p className="text-xs leading-5 text-muted">在独立 PG 管理会话检查维护结果、残留事务和实际后端；取消/失败时可能存在部分进展。若 PG 实例或来源发生变化，系统拒绝解除。解除后仍需手动恢复普通同步和 New API。</p><label className="flex items-start gap-2"><input type="checkbox" checked={reviewed} onChange={e=>setReviewed(e.target.checked)}/>已核对维护结果及残留会话，允许解除分析站维护锁。</label><label className="flex flex-col gap-1">输入 <code>{'REVIEW '+latest.source_site}</code><input aria-label="核验确认串" value={review} onChange={e=>setReview(e.target.value)} className="rounded border border-line p-2"/></label><Btn disabled={!secure||busy||view.audit_failed||!reviewed||review!=='REVIEW '+latest.source_site} onClick={()=>operate('review')}>核验并解除维护锁</Btn></div>}
   </div>
  </Panel>}
  <Panel title="维护审计记录"><div className="overflow-auto"><table><thead><tr><th>操作</th><th>结果</th><th>开始 / 结束</th><th>人工核验</th></tr></thead><tbody>{(view?.records||[]).map(r=><tr key={r.id}><td>{actions[r.action]||r.action}<div className="text-xs text-muted">{r.source_site}</div></td><td>{states[r.state]||r.state}</td><td>{stamp(r.started_at)}<div className="text-xs text-muted">{stamp(r.finished_at)}</div></td><td>{stamp(r.reviewed_at)}</td></tr>)}</tbody></table></div><p className="px-5 py-3 text-xs text-muted">最近 30 次；独立稳定配置卷保存，记录来源、时间、阶段和结果，不记录账号密码。Portal 使用共享管理员身份，不能区分具体操作人员。</p></Panel>
 </div>
}
