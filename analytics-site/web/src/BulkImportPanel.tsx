import React,{useState,useEffect,useRef} from 'react'
import DateRangePicker from './DateRangePicker'
import SelfIdentityCheck from './SelfIdentityCheck'
import CatchupPanel from './CatchupPanel'
import {formatBytes,formatCPUQuota} from './ResourceDiagnostics'

const kinds=['使用日志','登录日志','绘图日志','任务日志']
const keys=['common','login','drawing','task']
const fmt=(v:number)=>Number(v||0).toLocaleString('zh-CN',{maximumFractionDigits:0})
const localDate=(offset=0)=>new Date(Date.now()+8*3600000+offset*86400000).toISOString().slice(0,10)
const dateAt=(epoch:number)=>epoch?new Date(epoch*1000+8*3600000).toISOString().slice(0,10):'—'
const timeAt=(epoch:number)=>epoch?new Date(epoch*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const elapsedText=(seconds:number)=>{const n=Math.max(0,Math.floor(seconds));return [Math.floor(n/3600),Math.floor(n/60)%60,n%60].map(x=>String(x).padStart(2,'0')).join(':')}
const states:Record<string,string>={running:'导入中',stopping:'正在停止',success:'已完成',stopped:'已停止',failed:'导入失败',interrupted:'服务重启 · 待恢复'}
const fieldClass='w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-100'

type Budget={memory_mb:number;threads:number;spill_mb:number}
type BatchTiming={pg_read_ms:number;source_pace_ms?:number;gate_wait_ms?:number;engine_open_ms:number;stage_pace_ms?:number;stage_ms:number;compare_ms:number;parquet_ms:number;verify_ms:number;publish_ms:number;cleanup_ms?:number;total_ms:number;other_ms:number}
const timingFields=[['PG 读取（含连接和解码）','pg_read_ms'],['PG 数据限速等待','source_pace_ms'],['DuckDB 执行槽等待','gate_wait_ms'],['DuckDB 初始化','engine_open_ms'],['标准化数据限速等待','stage_pace_ms'],['批量写入临时表','stage_ms'],['历史身份去重','compare_ms'],['Parquet 写入','parquet_ms'],['精确回读及摘要','verify_ms'],['快照发布','publish_ms'],['引擎释放与清理','cleanup_ms'],['其他 / 管理开销','other_ms']] as const
const duration=(ms?:number)=>ms===undefined?'—':(ms/1000).toFixed(2)+'s'
type Job={id:string;state:string;catchup?:boolean;io_bytes_per_second?:number;auto_resume?:boolean;task_repair_from?:number;task_repair_done?:boolean;from:number;to:number;batch_size:number;effective_batch_size?:number;budget?:Budget;phase?:string;rank_day?:string;rank_days_remaining?:number;retries?:number;source_retries?:number;source_timeout_seconds?:number;source_batch_mb?:number;last_batch_rows?:number;last_batch_bytes?:number;last_batch_stop?:string;last_batch_timing?:BatchTiming;recent_batch_timing?:{count:number;mean:BatchTiming;p95:BatchTiming};rank_rebuild_ms?:number;rank_last_day_ms?:number;rank_rebuilt_days?:number;rank_day_started_at?:number;final_publish_ms?:number;source_retry_reason?:string;started:number;finished:number;kind:string;completed_kinds:number;kind_rows:number[];rows:number;pages:number;cursor_unix:number;rows_per_second:number;last_page_at:number;error?:string}
export default function BulkImportPanel({status,liveSyncReceivedAt,liveSyncRequestedAt,liveSyncFailed,reload,api,post,reportError,toast,Modal,Btn,Badge}:any){
 const [from,setFrom]=useState(()=>localDate(-30)),[to,setTo]=useState(()=>localDate())
 const [pgTimeout,setPGTimeout]=useState('60'),[sourceMB,setSourceMB]=useState('4')
 const [batch,setBatch]=useState('5000'),[confirm,setConfirm]=useState<'start'|'resume'|'stop'|null>(null),[ack,setAck]=useState(false)
 const [pending,setPending]=useState(false),[localJob,setLocalJob]=useState<Job|null>(null),[now,setNow]=useState(()=>Math.floor(Date.now()/1000))
 const lock=useRef(false),ackAt=useRef(0)
 const sync=status?.sync||{}
 const checkpoint=sync.bulk_checkpoint
 const ceilings=status?.engine_budget_limits||{}
 const [resources,setResources]=useState<Budget|null>(null)
 const budget=resources||ceilings.default_bulk||{memory_mb:400,threads:1,spill_mb:8192}
 const maxMemory=ceilings.max_memory_mb??512,maxThreads=ceilings.max_threads??1
 const resourceValid=Number.isInteger(budget.memory_mb)&&budget.memory_mb>=128&&budget.memory_mb<=maxMemory&&Number.isInteger(budget.threads)&&budget.threads>=1&&budget.threads<=maxThreads&&Number.isInteger(budget.spill_mb)&&budget.spill_mb>=256&&budget.spill_mb<=65536
 const updateBudget=(key:keyof Budget,v:string)=>setResources({...budget,[key]:Number(v)})
 const serverJob:Job|undefined=sync.bulk_import?.id?sync.bulk_import:undefined
 // Keep the acknowledged start/stop visible until status polling catches up.
 const job=localJob&&(!serverJob||localJob.id!==serverJob.id)?localJob:localJob?.state==='stopping'&&serverJob?.state==='running'?{...serverJob,state:'stopping'}:serverJob
 const active=job?.state==='running'||job?.state==='stopping'
 useEffect(()=>{
  if(!localJob)return
  // A successful poll begun after acknowledgment may reveal a service restart.
  if(!pending&&!serverJob&&liveSyncRequestedAt>ackAt.current){setLocalJob(null);return}
  if(serverJob&&(localJob.id===serverJob.id&&!(localJob.state==='stopping'&&serverJob.state==='running')||serverJob.started>localJob.started))setLocalJob(null)
 },[serverJob?.id,serverJob?.state,serverJob?.started,localJob?.id,localJob?.state,pending,liveSyncRequestedAt])
 useEffect(()=>{if(!active)return;setNow(Math.floor(Date.now()/1000));const timer=setInterval(()=>setNow(Math.floor(Date.now()/1000)),1000);return()=>clearInterval(timer)},[active])
 const days=Math.round((Date.parse(to+'T00:00:00+08:00')-Date.parse(from+'T00:00:00+08:00'))/86400000)
 useEffect(()=>{setPGTimeout(String(checkpoint?.source_timeout_seconds||60));setSourceMB(String(checkpoint?.source_batch_mb||4))},[checkpoint?.id])
 const sourceOptions:number[]=ceilings.source_batch_mb_options||[4,8,16,32,64]
 const sourceAllowed=(n:number)=>sourceOptions.includes(n)&&(n===4||n<=Math.floor(budget.memory_mb/(ceilings.source_batch_memory_ratio||8)))
 const sourceMBNumber=Number(sourceMB),sourceValid=sourceAllowed(sourceMBNumber)
 const timeoutNumber=Number(pgTimeout),timeoutValid=Number.isInteger(timeoutNumber)&&timeoutNumber>=5&&timeoutNumber<=120
 const batchNumber=Number(batch)
 const valid=Number.isInteger(days)&&days>0&&days<=365&&Number.isInteger(batchNumber)&&batchNumber>=1&&batchNumber<=10000
 const canRun=status?.mode==='mirror'&&sync.paused&&!sync.running&&!active&&!pending&&resourceValid&&timeoutValid&&sourceValid&&Number.isInteger(batchNumber)&&batchNumber>=1&&batchNumber<=10000
 const eligible=canRun&&valid&&!checkpoint?.catchup
 const canResume=canRun&&!!checkpoint?.id&&!checkpoint?.catchup
 const rangeError=!(days>0&&days<=365)?'起始日期必须早于截止日期，且最多365天。':!Number.isInteger(batchNumber)||batchNumber<1||batchNumber>10000?'请输入1至10000之间的整数。':''
 async function perform(action:'start'|'resume'|'stop'){
  if(lock.current)return
  if(action==='start'&&(!eligible||!ack)||action==='resume'&&(!canResume||!ack))return
  if(action==='stop'&&(!job?.id||job.state!=='running'))return
  lock.current=true;setPending(true);setConfirm(null)
  try{
   const result:Job=action==='stop'?await post('/admin/bulk-import/stop',{id:job!.id}):await post('/admin/bulk-import/start',{from_date:action==='resume'?dateAt(checkpoint.from):from,to_date:action==='resume'?dateAt(checkpoint.to):to,batch_size:batchNumber,source_timeout_seconds:timeoutNumber,source_batch_mb:sourceMBNumber,resources:budget,...(action==='resume'?{resume_id:checkpoint.id}:{})})
   ackAt.current=Date.now();setLocalJob(result);setNow(Math.floor(Date.now()/1000))
   await reload()
   toast(action==='stop'?'已请求停止，等待任务安全退出':action==='resume'?'已从持久化断点恢复':'历史批量导入已启动')
  }catch(e:any){reportError(e.message);await reload()}finally{lock.current=false;setPending(false)}
 }
 const current=job?keys.indexOf(job.kind):-1
 const age=liveSyncReceivedAt?Math.max(0,now-Math.floor(liveSyncReceivedAt/1000)):0
 const serverNow=sync.observed_at&&liveSyncReceivedAt?sync.observed_at+age:now
 const elapsed=job?Math.max(0,(job.finished||serverNow)-job.started):0
 const stale=active&&(liveSyncFailed||!!liveSyncReceivedAt&&age>15)
 const recent=job&&job.last_page_at>0&&serverNow-job.last_page_at<=15
 const speed=active&&job?(stale?'进度刷新延迟':job.phase==='rank'?'重建汇总中':job.phase==='publish'?'发布快照中':job.phase==='source_retry'?'PG 读取退避':job.phase==='retry'?'批次重试中':recent?(job.rows_per_second>0?fmt(job.rows_per_second):'速度待更新'):'等待下一批'):'—'
 return <section data-testid="bulk-import-panel" className="rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610]">
  <header className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-4"><div><h3 className="font-semibold text-[15px]">历史批量导入</h3><p className="mt-1 text-xs text-muted">首次初始化 · 停服期间补录历史数据</p></div><Badge tone="warn">维护操作</Badge></header>
  <div className="p-4 sm:p-5 space-y-5">
   <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-6 text-amber-900"><b>请先停止业务写入，并暂停普通同步。</b> 分批导入四类日志，跳过应用层 I/O 限速；PG 只读、内存、磁盘及宿主硬限速保护仍生效。analytics-site 服务需要保持运行。</div>
   <CatchupPanel status={status} active={active} pending={pending} reload={reload} post={post} reportError={reportError} toast={toast} Btn={Btn} Badge={Badge} Modal={Modal}/>
   <fieldset disabled={active||pending||status?.mode!=='mirror'||!!checkpoint?.catchup} className="min-w-0 space-y-4">
    <DateRangePicker dateOnly value={{start:from,end:to}} disabled={active||pending||status?.mode!=='mirror'} onChange={v=>{setFrom(v.start);setTo(v.end)}}/>
    <div className="flex flex-wrap items-end gap-3">
     <label className="flex min-w-0 flex-1 flex-col gap-1.5 sm:max-w-[230px]"><span className="text-xs font-medium text-muted">每批最大行数</span><input type="number" min={1} max={10000} step={1} className={fieldClass} value={batch} onChange={e=>setBatch(e.target.value)}/></label>
     <div className="flex gap-1.5">{[1000,5000,10000].map(n=><button key={n} type="button" onClick={()=>setBatch(String(n))} className={'rounded-lg border px-3 py-2.5 text-xs font-medium '+(batch===String(n)?'border-teal-600 bg-teal-50 text-accent':'border-line bg-white text-muted')}>{fmt(n)}</button>)}</div>
    </div>
    <label className="flex max-w-[230px] flex-col gap-1.5"><span className="text-xs font-medium text-muted">PG 单条语句超时（秒，5–120）</span><input aria-label="历史导入 PG 超时" type="number" min={5} max={120} step={1} className={fieldClass} value={pgTimeout} onChange={e=>setPGTimeout(e.target.value)}/></label>
    <p className="text-xs text-muted">默认 60 秒，仅本次历史导入生效。源端读取超时自动缩批，原游标最多重试四次；普通同步仍为 5 秒。</p>{!timeoutValid&&<p className="text-xs text-rose-700">PG 超时须为 5–120 秒的整数。</p>}
    <div className="rounded-lg border border-line p-3 space-y-2" data-testid="bulk-source-batch-budget"><label className="block text-xs font-medium text-muted" htmlFor="bulk-source-batch-mb">每批最大源数据容量（MB）</label><div className="flex flex-wrap gap-2 items-center"><select id="bulk-source-batch-mb" className={fieldClass+' max-w-[230px]'} value={sourceMB} onChange={e=>setSourceMB(e.target.value)}>{sourceOptions.map(n=><option key={n} value={n} disabled={!sourceAllowed(n)}>{n} MB{n===4?'（原默认）':''}{!sourceAllowed(n)?' · 内存预算不足':''}</option>)}</select><span className="text-xs text-muted">达到行数或字节任一上限即结束读取。</span></div><p className="text-xs text-muted">仅本次历史导入；按 PG 原始 JSON 字节计量，不是 IO 限速。扩大后每批固定开销可能减少，内存消耗也会上升。字节预算不得超过 DuckDB 内存预算的 1/8（原 4 MB 档除外）。</p>{!sourceValid&&<p role="alert" className="text-xs text-rose-700">请降低单批容量，或在下方提高本次内存预算。</p>}</div>
    <div className="rounded-lg border border-line p-4 space-y-3" data-testid="bulk-resources">
     <div className="flex flex-wrap justify-between gap-2"><b className="text-sm">本次导入资源预算</b><button type="button" className="text-xs text-accent" onClick={()=>setResources(null)}>恢复推荐配置</button></div>
     <div className="text-xs text-muted">实际容器：{formatCPUQuota(status?.resource?.sample?.cpu_max)} · {formatBytes(status?.resource?.sample?.memory_max,true)}；可用磁盘 {formatBytes(ceilings.disk_free_bytes)}。硬限制由部署层调整，内存预算最多使用已观测容器上限的 50%。</div>
     <div className="grid gap-3 sm:grid-cols-3">{([['memory_mb','DuckDB 内存（MB）',128,maxMemory],['threads','线程数',1,maxThreads],['spill_mb','临时磁盘（MB）',256,65536]] as const).map(([key,label,min,max])=><label key={key} className="flex flex-col gap-1 text-xs text-muted">{label}<input type="number" min={min} max={max} step={1} className={fieldClass} value={budget[key]} onChange={e=>updateBudget(key,e.target.value)}/></label>)}</div>
     <p className="text-xs text-muted">仅作用于本次导入；下一次普通任务仍使用日常预算。磁盘实际可用额度会自动保留安全余量。</p>
     {!resourceValid&&<p role="alert" className="text-xs text-rose-700">资源配置超出安全范围。</p>}
    </div>
   </fieldset>
   <div className="flex flex-wrap items-center justify-between gap-3 border-y border-line py-3 text-sm">
    <div className="text-muted">范围 <b className="text-ink num">{valid?days+' 天':'—'}</b><span className="mx-3 text-slate-300">|</span>4 类日志<span className="mx-3 text-slate-300">|</span>应用层 IO <b className="text-ink">不限速</b></div>
    <div className="flex flex-wrap gap-2">{checkpoint&&!checkpoint.catchup&&<Btn primary disabled={!canResume} onClick={()=>{setAck(false);setConfirm('resume')}}>从断点继续</Btn>}<Btn primary={!checkpoint} icon="database" disabled={!eligible} onClick={()=>{setAck(false);setConfirm('start')}}>{checkpoint?.catchup?'请先完成快速追平':checkpoint?'从头重新导入':'开始批量导入'}</Btn></div>
   </div>
   {rangeError&&<p className="text-xs text-rose-700">{rangeError}</p>}
   <SelfIdentityCheck from={from} to={to} status={status} api={api} post={post} disabled={!valid||active||pending||status?.mode!=='mirror'||!sync.paused||sync.running||!!checkpoint} Btn={Btn} Badge={Badge}/>
   {checkpoint&&!checkpoint.catchup&&<div className="rounded-lg bg-teal-50 px-3 py-2 text-xs text-teal-800" data-testid="bulk-checkpoint">持久化断点：{dateAt(checkpoint.from)} 至 {dateAt(checkpoint.to)}（不含），已提交 {fmt(checkpoint.rows)} 行 / {fmt(checkpoint.pages)} 批。继续将沿用原日期范围，不重扫已提交批次；可调整本次资源和批次上限。</div>}
   {!active&&status?.mode==='mirror'&&(!sync.paused||sync.running)&&<p className="text-xs text-muted">{sync.paused?'等待当前同步轮次结束后即可导入。':'请使用上方「暂停同步」按钮，确认维护窗口后再开始。'}</p>}
   {status?.mode!=='mirror'&&<p className="text-xs text-muted">演示模式不支持历史批量导入。</p>}
   {job&&<div data-testid="bulk-import-progress" className="overflow-hidden rounded-lg border border-line">
    <div className="flex flex-wrap items-center justify-between gap-3 bg-slate-50 px-4 py-3">
     <div><div className="flex flex-wrap items-center gap-2"><b>{job.catchup?'最近快速追平任务':'最近批量任务'}</b><span data-testid="bulk-job-state"><Badge tone={job.state==='success'?'good':job.state==='failed'?'bad':'warn'}>{states[job.state]||job.state}</Badge></span></div><p className="mt-1 text-xs text-muted">{job.catchup?timeAt(job.from):dateAt(job.from)} 至 {job.catchup?timeAt(job.to):dateAt(job.to)}（不含） · 每批 {fmt(job.batch_size)} 行{job.catchup?' · 估算限速 '+(Number(job.io_bytes_per_second)/1e6)+' MB/s':''}</p></div>
     {active&&<Btn danger disabled={pending||job.state==='stopping'} onClick={()=>setConfirm('stop')}>{job.state==='stopping'?'正在停止…':'停止导入'}</Btn>}
    </div>
    <div className="grid grid-cols-2 gap-3 border-y border-line px-4 py-4 sm:grid-cols-4">
     {[['累计导入',fmt(job.rows),'行'],['最近批次速度',speed,active&&!stale&&recent&&job&&job.rows_per_second>0&&['scan','task_repair'].includes(job.phase||'')?'行/秒':''],['已耗时',elapsedText(elapsed),''],['已完成类别',job.completed_kinds+' / 4','']].map(([label,value,unit])=><div key={label} data-testid={label==='累计导入'?'bulk-job-rows':undefined}><div className="text-xs text-muted">{label}</div><div className="num mt-1 text-lg font-semibold break-words">{value}<span className="ml-1 text-xs font-normal text-muted">{unit}</span></div></div>)}
    </div>
    <div className="px-4 py-3">
     <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">{kinds.map((label,i)=>{const done=i<job.completed_kinds,running=active&&i===current;return <div key={label} className={'rounded-md border px-3 py-2 '+(done?'border-emerald-200 bg-emerald-50':running?'border-teal-300 bg-teal-50':'border-line bg-white')}><div className="flex justify-between gap-1 text-xs"><span>{label}</span><span className={done||running?'text-accent':'text-muted'}>{done?'完成':running?'处理中':i===current&&job.state==='stopped'?'已停止':i===current&&job.state==='failed'?'失败':'待处理'}</span></div><div className="num mt-1 font-semibold">{fmt(job.kind_rows?.[i]||0)} 行</div></div>})}</div>
     <p className="mt-3 text-xs leading-5 text-muted">{active?(job.phase==='rank'?'正在重建日级排行和经营总览 '+(job.rank_day||'')+'，剩余 '+(job.rank_days_remaining??0)+' 天':job.phase==='source_retry'?'PG 读取失败，原游标缩批退避 · '+(job.source_retry_reason||''):job.phase==='retry'?'资源不足，正在缩小批次重试':job.phase==='publish'?'正在发布最终覆盖范围与水位':job.phase==='task_repair'?'按 updated_at 补齐旧任务状态 · 游标 '+timeAt(job.cursor_unix):current>=0?'当前游标：'+timeAt(job.cursor_unix):'正在检查 PG 数据源'):'结束时间：'+timeAt(job.finished)} · 已提交 {fmt(job.pages)} 批。行数包括已存在的重复扫描记录；源总行数未预先统计，不显示估算百分比。</p>
     {job.catchup&&job.task_repair_from&&<p className="mt-2 text-xs text-muted">任务状态修正区间：{timeAt(job.task_repair_from)} — {timeAt(job.to)}（不含） · {job.task_repair_done?'已扫描完成':'待完成'}</p>}
     {active&&<p className="mt-2 text-xs text-muted" data-testid="bulk-progress-freshness">{stale?"进度刷新延迟，显示最近一次已确认状态；导入任务仍由服务端管理。":liveSyncReceivedAt?"进度最近更新："+timeAt(sync.observed_at)+"（服务端时间）":"正在读取服务端实时进度…"}</p>}
      <p className="mt-2 text-xs text-muted">实际行数上限 {fmt(job.effective_batch_size||job.batch_size)} · 源数据上限 {job.source_batch_mb||4} MB · PG 读取超时 {job.source_timeout_seconds||60} 秒 · PG 重试 {fmt(job.source_retries||0)} 次 · 资源退避 {fmt(job.retries||0)} 次{job.budget?' · DuckDB '+(job.catchup?'授权上限 ':'')+job.budget.memory_mb+' MB / '+job.budget.threads+' 线程 / spill '+job.budget.spill_mb+' MB':''}</p>
     {!!job.last_batch_rows&&<p className="mt-2 text-xs text-muted">最近已提交批次：{fmt(job.last_batch_rows)} 行 / {((job.last_batch_bytes||0)/1000000).toFixed(2)} MB · {({rows:'达到行数上限',bytes:'达到字节上限',exhausted:'扫描至区间末尾'} as Record<string,string>)[job.last_batch_stop||'']||'结束原因未采集'}</p>}
     {job.last_batch_timing&&<div className="mt-3 rounded-lg border border-line p-3 text-xs space-y-2">
       <div className="flex flex-wrap justify-between gap-2"><b>已提交批次耗时</b><span>最近批次 {duration(job.last_batch_timing.total_ms)}{job.recent_batch_timing?' · 最近 '+job.recent_batch_timing.count+' 批均值 '+duration(job.recent_batch_timing.mean.total_ms)+' · P95 '+duration(job.recent_batch_timing.p95.total_ms):''}</span></div>
       <div className="overflow-x-auto"><table className="w-full min-w-[420px] text-xs"><thead><tr><th className="text-left">阶段</th><th className="text-right">最近批次</th><th className="text-right">平均</th><th className="text-right">P95</th></tr></thead><tbody>{timingFields.filter(([,k])=>job.last_batch_timing![k]!==undefined).map(([name,k])=>{const ms=job.last_batch_timing![k]??0,p=100*ms/Math.max(1,job.last_batch_timing!.total_ms);return <tr key={k}><td><div className="flex justify-between gap-2"><span>{name}</span><span className="text-muted">{p.toFixed(0)}%</span></div><div className="mt-1 h-1.5 rounded bg-slate-100"><div className="h-full rounded bg-teal-600" style={{width:Math.min(100,p)+'%'}}/></div></td><td className="text-right tabular-nums">{duration(ms)}</td><td className="text-right tabular-nums">{duration(job.recent_batch_timing?.mean[k])}</td><td className="text-right tabular-nums">{duration(job.recent_batch_timing?.p95[k])}</td></tr>})}</tbody></table></div>
       <p className="text-muted">最近最多 20 个成功非空批次，本次启动内采集；各阶段 P95 独立计算，不可相加。不含失败重试和最终日级汇总。</p></div>}
      {(job.phase==='rank'||job.phase==='publish'||!!job.rank_rebuilt_days||!!job.rank_rebuild_ms||!!job.final_publish_ms)&&<div className="mt-3 rounded-lg border border-line p-3 text-xs space-y-2"><b>最终日级统计重建与发布</b><div className="grid grid-cols-2 gap-2 sm:grid-cols-4">{[['本次重建累计',duration(job.rank_rebuild_ms)],['已重建天数',fmt(job.rank_rebuilt_days||0)+' 天'],['最近一天',duration(job.rank_last_day_ms)],['最终水位发布',duration(job.final_publish_ms)]].map(([label,value])=><div key={label}><div className="text-muted">{label}</div><div className="mt-1 font-medium tabular-nums">{value}</div></div>)}</div>{job.phase==='rank'&&job.rank_day_started_at&&<p className="text-muted">当前日期 {job.rank_day} · 开始于 {timeAt(job.rank_day_started_at)}</p>}</div>}
      {job.error&&<p role="alert" className="mt-2 break-all text-sm text-rose-700">{job.error}</p>}
     {['stopped','failed','interrupted'].includes(job.state)&&<p className="mt-2 text-xs text-amber-800">已提交批次保留；如有断点，请在对应导入/追平入口继续。未完整扫描的范围不会推进同步水位。</p>}
     {!active&&job.state==='success'&&<p className="mt-2 text-xs text-emerald-700">{job.catchup?(job.auto_resume?'已发布追平水位，按选项恢复普通同步；仍需核对修正窗口和数据完整性。':'已发布追平水位，普通同步保持暂停；核对后可手动恢复。'):'已结束。请核对覆盖范围及查询结果，再手动恢复普通同步。'}</p>}
    </div>
   </div>}
   <p className="text-xs leading-5 text-muted">任务在服务端运行，刷新或离开页面不影响导入；停止请求会等待当前工作安全退出。服务重启不会自动续跑；如存在持久化断点，普通同步保持暂停，管理员可手动继续。快速追平存在断点时禁止恢复普通同步或切换为不限速历史导入，须先完成该任务。旧历史导入断点仍沿用原有行为。</p>
  </div>
  {confirm&&<Modal title={confirm==='resume'?'确认从断点继续':confirm==='start'?'确认历史批量导入':'停止历史批量导入'} onClose={()=>setConfirm(null)}>
   <div className="space-y-4"><p className="text-sm leading-6 text-muted">{confirm==='resume'?'从 '+dateAt(checkpoint?.from)+' 至 '+dateAt(checkpoint?.to)+' 的已提交断点继续，沿用原覆盖范围，不重扫此前批次。':confirm==='start'?'将扫描 '+from+' 至 '+to+'（不含截止日）共 '+days+' 天的四类日志，每批最多 '+fmt(batchNumber)+' 行 / '+sourceMBNumber+' MB 原始数据。导入不受应用层 IO 限速。':'将请求取消正在运行的任务，已经提交的批次不会回滚，普通同步仍保持暂停。'}</p>
   {confirm!=='stop'&&<label className="flex items-start gap-2 rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm"><input className="mt-1" type="checkbox" checked={ack} onChange={e=>setAck(e.target.checked)}/>我已确认业务处于停服维护窗口，普通同步已暂停。</label>}
   <div className="flex flex-wrap justify-end gap-2"><Btn onClick={()=>setConfirm(null)}>取消</Btn><Btn primary={confirm!=='stop'} danger={confirm==='stop'} disabled={pending||confirm==='start'&&(!ack||!eligible)||confirm==='resume'&&(!ack||!canResume)} onClick={()=>perform(confirm)}>{confirm==='resume'?'确认继续':confirm==='start'?'确认并启动':'确认停止'}</Btn></div></div>
  </Modal>}
 </section>
}
