import {useConfirm} from './ConfirmDialog'
import React,{useEffect,useState} from 'react'
type Obj=Record<string,any>
export const queryJobErrors:Obj={
 QUERY_QUEUE_FULL:'后台计算队列已满，请等待已有任务或取消不需要的任务',
 RESOURCE_MEMORY_PRESSURE:'容器内存压力过高，已推迟新计算，请稍后重试',WARM_TARGET_COOLDOWN:'异常中断或高压取消的预热目标正在冷却',
 WARM_CATCHUP_PRIORITY:'严重数据积压，自动预热为同步追平让行',
 WARM_DEFERRED:'当前有查询或维护任务，预热请在空闲时重试',
 WARM_PREEMPTED:'预热已为查询、维护任务或资源保护让行；已完成的缓存保留，可稍后重试',
 WARM_STARTUP_DELAY:'服务刚启动，等待资源稳定',WARM_RESTART_COOLDOWN:'上次运行可能在预热期间中断，正在重启保护退避',WARM_RESOURCE_PRESSURE:'资源压力较高，暂缓预热',WARM_RESOURCE_THROTTLED:'资源紧张，降低预热频率',WARM_GUARD_STORAGE_ERROR:'无法保存资源保护记录，暂缓预热',WARM_INTERRUPTED:'上次预热中断，保留已完成进度并等待续跑',WARM_CHECKPOINT_WRITE_FAILED:'预热断点写入失败，重启后可能无法恢复最新进度',WARM_CHECKPOINT_READ_FAILED:'无法读取预热断点，请重新检查并启动缺失日期预热',
 QUERY_JOB_EXPIRED:'查询任务已过期，请重新查询',
 QUERY_CANCELED:'查询已取消',QUERY_TIMEOUT:'后台计算超过时间预算，请检查资源或预聚合覆盖',
 QUERY_MEMORY_LIMIT:'DuckDB 计算预算仍不足；可缩短查询范围，或在资源充足时重试。容器未必发生 OOM',
 QUERY_SPILL_LIMIT:'DuckDB 临时磁盘预算或剩余空间不足；请检查系统设置',
 SPILL_DISK_LOW:'磁盘剩余空间不足，请先扩容或安全清理旧数据',
 QUERY_INTERRUPTED:'DuckDB 计算已中断',QUERY_RESULT_LIMIT:'查询结果超过响应大小预算',
 QUERY_EXECUTION_FAILED:'查询执行失败，请检查任务阶段及服务诊断',
 PARQUET_MISMATCH:'预聚合文件逐字段校验不一致，未发布',
 DAILY_WARM_ACTIVE:'已有自然日预热任务，请先完成或停止',DAILY_WARM_CHANGED:'预热任务状态已改变，请刷新',REDIS_CACHE_WRITE_FAILED:'Redis 缓存读取或写入失败，请检查连接及容量',SNAPSHOT_CHANGED:'快照已更新，等待重新检查',SYNC_BUSY:'同步或维护任务执行中',WINDOW_NOT_COVERED:'所选日期不再处于快照覆盖范围',CONSISTENCY_CHANGED:'快照、来源或差异已变化，请重新检查',CONSISTENCY_UNSAFE_REPAIR:'目标日为空、存在重复身份或跨日冲突；拒绝自动替换',INVALID_QUERY_JOB:'无效的后台计算请求'
}
const phases:Obj={waiting:'等待后台任务执行',cache:'检查快照及结果缓存',maintenance:'等待历史导入安全结束',engine_wait:'等待 DuckDB 计算资源',engine:'准备分析引擎',prepare:'准备日级状态与边界数据',rank_partition:'流式分桶历史状态',rank_buckets:'逐桶精确统计',rank_serial:'低内存重试 · 逐维精确统计',rank_merge:'合并全局排行',log_count:'逐日精确统计日志总数',error_drilldown:'按分片汇总用户、令牌、渠道',aggregate:'合并金额、Token 和计数',requests:'精确合并请求身份与错误码',latency:'计算精确耗时分布和分位数',recent:'计算最近 60 秒 RPM / TPM',ranking:'计算分类排行',restore_connect:'连接对象存储',restore_stream:'流式校验解包',restore_verify:'校验恢复目录',restore_bind:'校验源身份并准备恢复',self_identity:'逐日检查原始请求 ID',consistency:'逐日核对 PG 与 Parquet',consistency_repair:'重建并校验异常分区',rebuild:'逐日补建预聚合',warm:'预热统计与五维排行',done:'已完成'}
const states:Obj={queued:'排队中',running:'计算中',canceling:'正在取消',canceled:'已取消',success:'已完成',failed:'失败'}
const operations:Obj={statistics:'经营总览',rankings:'五维排行',ranking:'排行明细','log-count':'日志总数','error-drilldown':'错误归因下钻','self-ranking':'对外用户排行','self-identity':'个人排行原始 ID 检查','data-consistency':'数据一致性检查','data-consistency-repair':'数据一致性修复','backup-restore':'备份恢复','backup-prepare':'恢复来源校验',rebuild:'补建预聚合',warm:'缓存预热'}
const presets=[['today','今天'],['yesterday','昨天'],['7d','近7天'],['30d','近30天'],['60d','近60天']]
const active=(j:Obj)=>['queued','running','canceling'].includes(j?.state)
const date=(v:any)=>v?new Date(v*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const pause=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms))
export async function waitForQueryJob(api:any,post:any,body:Obj,onProgress:(j:Obj)=>void,isCurrent:()=>boolean,signal:AbortSignal){
 let job:Obj|null=null,waiter='',released=false
 const release=()=>{
  if(!job?.id||!waiter||released)return
  released=true
  // Keepalive also covers pagehide. If the browser/network cannot deliver
  // release, the server expires this particular waiter's lease.
  void api('/query-jobs/'+job.id+'/release',{method:'POST',body:JSON.stringify({waiter_id:waiter}),keepalive:true}).catch(()=>{})
 }
 signal.addEventListener('abort',release,{once:true})
 try{
  if(signal.aborted||!isCurrent())return null
  // Do not abort the creation request: if it returns after navigation we
  // must still release the acknowledged waiter, not lose its token.
  job=await post('/query-jobs',body);waiter=job?.waiter_id||''
  while(isCurrent()&&!signal.aborted){
   if(!job)throw Error('查询任务不可用')
   onProgress(job)
   if(job.state==='success'&&job.result!==undefined)return job.result
   if(job.state==='failed')throw Error((queryJobErrors[job.error]||job.error||'查询失败')+'（阶段：'+(phases[job.phase]||job.phase)+'）')
   if(job.state==='canceled')throw Error(queryJobErrors.QUERY_CANCELED)
   if(job.state!=='success')await pause(900)
   if(!isCurrent()||signal.aborted)break
   job=await api('/query-jobs/'+job.id+(waiter?'?waiter_id='+encodeURIComponent(waiter):''),{signal})
   if(job?.state==='success'&&job.result===undefined)throw Error('查询结果不可用，请重新查询')
  }
  if(signal.aborted&&isCurrent())throw Error(queryJobErrors.QUERY_CANCELED)
  return null
 }finally{signal.removeEventListener('abort',release);release()}
}
export function JobProgress({job,onCancel}:{job:Obj;onCancel:()=>void}){
 const total=Number(job.total||0),done=Number(job.done||0)
 return <section data-testid="query-job-progress" className="rounded-xl border border-line bg-white p-5 space-y-3">
  <div className="flex flex-wrap items-center justify-between gap-3"><div><div className="flex items-center gap-2 font-semibold"><span className="size-4 animate-spin rounded-full border-2 border-slate-300 border-t-accent"/>{operations[job.operation]||'后台查询'} · {states[job.state]||job.state}</div><p className="mt-2 text-xs text-muted">{phases[job.phase]||'等待计算'}{total>0?' · '+done+' / '+total:''}</p></div>
  <button type="button" disabled={!active(job)||job.state==='canceling'} onClick={onCancel} className="rounded-lg border border-line px-3 py-2 text-sm text-muted">{job.state==='canceling'?'正在取消…':'取消查询'}</button></div>
  {total>0?<div className="h-2 rounded-full bg-slate-100 overflow-hidden"><div className="h-full bg-teal-600" style={{width:Math.min(100,100*done/total)+'%'}}/></div>:<p className="text-xs text-muted">当前阶段尚无可量化总量，不显示估算百分比。</p>}
  <p className="text-xs text-muted">固定快照计算，查询结果不会因为同步发布新版本而改变。无需重复提交；离开页面或取消只解除本页等待，最后一个等待者离开后才停止计算。</p>
 </section>
}
export default function QueryMaintenance({status,api,post,reload,reportError,toast,Panel,Btn,Badge}:any){
 const confirmAction=useConfirm()
 const [view,setView]=useState<Obj|null>(null),[busy,setBusy]=useState(false),[preset,setPreset]=useState('30d'),[dailyOverview,setDailyOverview]=useState(true),[dailyRanking,setDailyRanking]=useState(true)
 async function load(){try{setView(await api('/preaggregates'))}catch(e:any){reportError(e.message)}}
 useEffect(()=>{load();const timer=setInterval(load,5000);return()=>clearInterval(timer)},[])
 const daily=view?.daily_warm||{},policy=view?.warm_policy||{},auto=view?.auto_warm||{}
 const dailyActive=['waiting','running','paused'].includes(daily.state),dailyRows:Obj[]=view?.daily_hot||[]
 const dailyStates:Obj={waiting:'等待资源 / 自动续跑',running:'执行中',paused:'已暂停',success:'已完成',failed:'部分失败',canceled:'已停止'}
 const coverage=view?.coverage||{},jobs:Obj[]=(view?.jobs||[]).slice().sort((a:Obj,b:Obj)=>b.started-a.started)
 const sync=status?.sync||{},canRebuild=sync.paused&&!sync.running&&!sync.bulk_checkpoint
 async function act(path:string,body:Obj,message:string){
  setBusy(true)
  try{await post(path,body);await load();await reload();toast(message)}catch(e:any){reportError(e.message)}finally{setBusy(false)}
 }
 const cacheBadge=(v:any,warming=false)=>v===true?<Badge tone="good">已缓存</Badge>:warming?<Badge tone="warn"><span className="size-3 animate-spin rounded-full border-2 border-amber-600 border-t-transparent" aria-hidden="true"/>预热中</Badge>:v===false?<Badge>冷缓存</Badge>:<Badge>未覆盖 / 未知</Badge>
 return <div className="space-y-4" data-testid="preaggregate-management">
  <Panel title="日级预聚合覆盖" extra={<Btn onClick={load}>刷新检查</Btn>}>
   <div className="grid grid-cols-2 gap-4 p-5 sm:grid-cols-4">{[['有明细文件的日期',coverage.fact_days],['排行已建日期',coverage.rank_days],['总览已建日期',coverage.overview_days],['待补建日期',coverage.missing_days?.length]].map(([k,v])=><div key={k}><div className="text-xs text-muted">{k}</div><div className="mt-2 text-2xl font-semibold tabular-nums">{v??'—'}</div></div>)}</div>
   <div className="border-t border-line px-5 py-4 space-y-3"><p className="text-xs leading-5 text-muted">只统计当前快照覆盖范围内有使用日志文件的日期（没有日志的自然日不需要生成数据）。日级预聚合随普通同步及历史导入维护，旧版本数据可直接从 Parquet 补建，不读取 PG。</p>
   {!!coverage.missing_days?.length&&<div className="flex flex-wrap gap-1.5 max-h-32 overflow-auto">{coverage.missing_days.map((d:string)=><span className="rounded bg-amber-50 px-2 py-1 text-xs text-amber-900" key={d}>{d}</span>)}</div>}
   <div className="flex flex-wrap items-center gap-2"><Btn disabled={busy||!view?.snapshot?.snapshot_id} onClick={()=>act('/admin/verify',{},'当前快照文件校验通过')}>校验快照文件</Btn><Btn primary disabled={busy||!canRebuild||!coverage.missing_days?.length} onClick={()=>act('/admin/preaggregates/rebuild',{},'已提交预聚合补建任务')}>补建缺失预聚合</Btn></div>
   {!canRebuild&&<p className="text-xs text-amber-800">补建前请在「数据源与同步」暂停普通同步，等待写入结束，并完成现有历史导入断点。</p>}</div>
  </Panel>
  <Panel title="热点窗口缓存" extra={<div className="flex flex-wrap items-center gap-2"><Badge tone={policy.auto_enabled?'good':'warn'}>{policy.auto_enabled?'自动预热开启':'自动预热关闭'}</Badge><select aria-label="预热时间范围" className="rounded-lg border border-line p-2 text-sm" value={preset} onChange={e=>setPreset(e.target.value)}>{presets.map(([k,v])=><option key={k} value={k}>{v}</option>)}</select><Btn primary disabled={busy||sync.running||!!sync.bulk_checkpoint||!view?.snapshot?.snapshot_id} onClick={()=>act('/admin/preaggregates/warm',{preset},'已提交缓存预热任务')}>立即预热</Btn></div>}>
   <div className="overflow-auto"><table><thead><tr><th>时间窗口</th><th>经营总览</th><th>五维排行（首页50条）</th></tr></thead><tbody>{(view?.hot||[]).map((r:Obj)=><tr key={r.preset}><td>{presets.find(p=>p[0]===r.preset)?.[1]||r.preset}</td><td>{cacheBadge(r.overview,r.overview_warming)}</td><td>{cacheBadge(r.ranking,r.ranking_warming)}</td></tr>)}</tbody></table></div><p className="px-5 py-4 text-xs leading-6 text-muted">仅查询当前快照、无筛选条件的 Redis Key 是否存在；不同筛选条件需要独立计算。完整历史窗口按文件指纹复用；历史与滚动缓存有效期可在配置中心设置。总览显示的是历史统计缓存，RPM / TPM 由当前快照单独计算。当天同步不会使未变更历史失效。开启自动预热后，今天、昨天、近7天、近30天及近60天均自动轮询补热。「预热中」仅表示对应窗口的经营总览或五维排行正在生成缓存；已有有效缓存直接复用。自动与手动预热均为低优先级：交互查询或维护任务到来时取消预热，已完成的缓存保留；空闲后自动继续检查。同步发布新快照可能使滚动窗口重新变为冷缓存。</p>
  </Panel>
  <Panel title="完整自然日缓存" extra={<Badge tone={policy.auto_enabled?'good':'warn'}>{policy.auto_enabled?'自动预热开启':'自动预热关闭'}</Badge>}>
   <div className="p-5 space-y-3">
    <p className="text-sm text-muted">总览 <b>{dailyRows.filter(v=>v.overview===true).length} / {dailyRows.length}</b> · 五维排行 <b>{dailyRows.filter(v=>v.ranking===true).length} / {dailyRows.length}</b>。自动预热最近 {policy.days??'—'} 天；手动补热覆盖全部完整历史日期，不受自动开关及天数限制。</p>
    <p className="text-xs text-muted">自动预热：{!policy.auto_enabled?'已关闭':policy.blocked_reason?queryJobErrors[policy.blocked_reason]||policy.blocked_reason:auto.state==='running'?'正在计算':auto.state==='failed'?'上次失败':auto.state==='waiting'?'等待让行结束':'空闲检查'} {auto.target||''} {auto.error?queryJobErrors[auto.error]||auto.error:''} {auto.updated?date(auto.updated):''}。{policy.history_deferred?'当前积压超过1小时，暂缓自动历史预热。':''}策略在「系统设置 → 缓存与预热」修改。</p>
    <div className="flex flex-wrap items-center gap-3">
     <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={dailyOverview} disabled={dailyActive} onChange={e=>setDailyOverview(e.target.checked)}/>经营总览</label>
     <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={dailyRanking} disabled={dailyActive} onChange={e=>setDailyRanking(e.target.checked)}/>五维排行</label>
     <Btn primary disabled={busy||dailyActive||!dailyRows.length||!dailyOverview&&!dailyRanking||!!sync.bulk_checkpoint} onClick={()=>act('/admin/preaggregates/daily-warm',{overview:dailyOverview,ranking:dailyRanking},'已提交全部缺失日期预热')}>预热全部缺失日期</Btn>
    </div>
    {daily.persistence_error&&<p role="alert" className="text-xs text-amber-800">{queryJobErrors[daily.persistence_error]||daily.persistence_error}</p>}
    {daily.id&&<div className="rounded-lg border border-line p-3 space-y-2" data-testid="daily-warm-progress"><div className="flex items-center justify-between gap-2"><b>自然日预热 · {dailyStates[daily.state]||daily.state}</b><span className="text-sm tabular-nums">{Number(daily.done||0)+Number(daily.failed||0)} / {daily.total}</span></div>
     <div className="h-2 rounded bg-slate-100 overflow-hidden"><div className="h-full bg-teal-600" style={{width:(daily.total?100*(daily.done+daily.failed)/daily.total:100)+'%'}}/></div>
     <p className="text-xs text-muted">当前 {daily.date||'—'} · {daily.shape==='statistics-history'?'经营总览':daily.shape?'五维排行':'—'} · 已完成 {daily.done}（已有缓存 {daily.skipped}） · 失败 {daily.failed} {daily.error?' · '+(queryJobErrors[daily.error]||daily.error):''}</p>
     {dailyActive&&<div className="flex gap-2"><Btn disabled={busy} onClick={()=>act('/admin/preaggregates/daily-warm/control',{id:daily.id,action:daily.state==='paused'?'resume':'pause'},'已更新预热状态')}>{daily.state==='paused'?'继续':'暂停'}</Btn><Btn danger disabled={busy} onClick={()=>act('/admin/preaggregates/daily-warm/control',{id:daily.id,action:'stop'},'已停止预热')}>停止任务</Btn></div>}
    </div>}
   </div>
   <div className="max-h-72 overflow-auto"><table><thead><tr><th>日期</th><th>经营总览</th><th>五维排行</th></tr></thead><tbody>{dailyRows.map((r:Obj)=><tr key={r.preset}><td>{r.preset}</td><td>{cacheBadge(r.overview,r.overview_warming)}</td><td>{cacheBadge(r.ranking,r.ranking_warming)}</td></tr>)}</tbody></table></div>
  </Panel>
  <Panel title="后台任务" extra={<span className="text-xs text-muted">最多4个活动任务 · 单计算队列</span>}>
   <div className="overflow-auto"><table><thead><tr><th>任务</th><th>状态</th><th>阶段</th><th>等待者</th><th>开始</th><th>结果 / 操作</th></tr></thead><tbody>{jobs.map(j=><tr key={j.id}><td>{operations[j.operation]||j.operation}</td><td><Badge tone={j.state==='success'?'good':j.state==='failed'?'bad':'neutral'}>{states[j.state]||j.state}</Badge></td><td>{phases[j.phase]||j.phase}{j.total>0?' '+j.done+' / '+j.total:''}</td><td>{['statistics','rankings','ranking','log-count','error-drilldown','self-ranking','self-identity'].includes(j.operation)?j.waiters??0:'管理任务'}</td><td>{date(j.started)}</td><td>{active(j)?<Btn danger disabled={j.state==='canceling'||busy} onClick={async()=>{if(!busy&&await confirmAction({title:'确认停止后台任务',message:'将停止整个后台任务，该操作会影响所有共享等待者。',confirmLabel:'停止任务',danger:true,details:[{label:'任务',value:operations[j.operation]||String(j.operation)},{label:'任务 ID',value:String(j.id)}]}))await act('/query-jobs/'+j.id+'/cancel',{},'已请求停止整个任务')}}>停止任务</Btn>:j.error?queryJobErrors[j.error]||j.error:'—'}</td></tr>)}</tbody></table>{!jobs.length&&<p className="p-5 text-sm text-muted">暂无后台任务</p>}</div>
  </Panel>
 </div>
}
