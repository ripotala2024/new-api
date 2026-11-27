import React,{useState,useEffect,useRef} from 'react'

const kinds=['使用日志','登录日志','绘图日志','任务日志']
const keys=['common','login','drawing','task']
const fmt=(v:number)=>Number(v||0).toLocaleString('zh-CN',{maximumFractionDigits:0})
const localDate=(offset=0)=>new Date(Date.now()+8*3600000+offset*86400000).toISOString().slice(0,10)
const dateAt=(epoch:number)=>epoch?new Date(epoch*1000+8*3600000).toISOString().slice(0,10):'—'
const timeAt=(epoch:number)=>epoch?new Date(epoch*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const elapsedText=(seconds:number)=>{const n=Math.max(0,Math.floor(seconds));return [Math.floor(n/3600),Math.floor(n/60)%60,n%60].map(x=>String(x).padStart(2,'0')).join(':')}
const states:Record<string,string>={running:'导入中',stopping:'正在停止',success:'已完成',stopped:'已停止',failed:'导入失败'}
const fieldClass='w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-100'

type Job={id:string;state:string;from:number;to:number;batch_size:number;started:number;finished:number;kind:string;completed_kinds:number;kind_rows:number[];rows:number;pages:number;cursor_unix:number;rows_per_second:number;last_page_at:number;error?:string}
export default function BulkImportPanel({status,reload,post,reportError,toast,Modal,Btn,Badge}:any){
 const [from,setFrom]=useState(()=>localDate(-30)),[to,setTo]=useState(()=>localDate())
 const [batch,setBatch]=useState('5000'),[confirm,setConfirm]=useState<'start'|'stop'|null>(null),[ack,setAck]=useState(false)
 const [pending,setPending]=useState(false),[localJob,setLocalJob]=useState<Job|null>(null),[now,setNow]=useState(()=>Math.floor(Date.now()/1000))
 const lock=useRef(false)
 const sync=status?.sync||{}
 const serverJob:Job|undefined=sync.bulk_import?.id?sync.bulk_import:undefined
 // Keep the acknowledged start/stop visible until status polling catches up.
 const job=localJob&&(!serverJob||localJob.id!==serverJob.id||localJob.state==='stopping'&&serverJob.state==='running')?localJob:serverJob
 const active=job?.state==='running'||job?.state==='stopping'
 useEffect(()=>{
  if(!localJob)return
  if(!pending&&!serverJob){setLocalJob(null);return}
  if(serverJob&&(localJob.id===serverJob.id&&!(localJob.state==='stopping'&&serverJob.state==='running')||serverJob.started>localJob.started))setLocalJob(null)
 },[serverJob?.id,serverJob?.state,serverJob?.started,localJob?.id,localJob?.state,pending,status])
 useEffect(()=>{if(!active)return;setNow(Math.floor(Date.now()/1000));const timer=setInterval(()=>setNow(Math.floor(Date.now()/1000)),1000);return()=>clearInterval(timer)},[active])
 const days=Math.round((Date.parse(to+'T00:00:00+08:00')-Date.parse(from+'T00:00:00+08:00'))/86400000)
 const batchNumber=Number(batch)
 const valid=Number.isInteger(days)&&days>0&&days<=365&&Number.isInteger(batchNumber)&&batchNumber>=1&&batchNumber<=10000
 const eligible=status?.mode==='mirror'&&sync.paused&&!sync.running&&!active&&!pending&&valid
 const rangeError=!(days>0&&days<=365)?'起始日期必须早于截止日期，且最多365天。':!Number.isInteger(batchNumber)||batchNumber<1||batchNumber>10000?'请输入1至10000之间的整数。':''
 async function perform(action:'start'|'stop'){
  if(lock.current)return
  if(action==='start'&&(!eligible||!ack))return
  if(action==='stop'&&(!job?.id||job.state!=='running'))return
  lock.current=true;setPending(true);setConfirm(null)
  try{
   const result:Job=action==='start'?await post('/admin/bulk-import/start',{from_date:from,to_date:to,batch_size:batchNumber}):await post('/admin/bulk-import/stop',{id:job!.id})
   setLocalJob(result);setNow(Math.floor(Date.now()/1000))
   const refreshed=await reload()
   if(refreshed)setLocalJob(null)
   toast(action==='start'?'历史批量导入已启动':'已请求停止，等待任务安全退出')
  }catch(e:any){reportError(e.message);await reload()}finally{lock.current=false;setPending(false)}
 }
 const current=job?keys.indexOf(job.kind):-1
 const elapsed=job?Math.max(0,(job.finished||now)-job.started):0
 const speed=job&&active&&job.last_page_at>0&&now-job.last_page_at<=15?fmt(job.rows_per_second):active?'等待下一批':'—'
 return <section data-testid="bulk-import-panel" className="rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610]">
  <header className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-4"><div><h3 className="font-semibold text-[15px]">历史批量导入</h3><p className="mt-1 text-xs text-muted">首次初始化 · 停服期间补录历史数据</p></div><Badge tone="warn">维护操作</Badge></header>
  <div className="p-4 sm:p-5 space-y-5">
   <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-6 text-amber-900"><b>请先停止业务写入，并暂停普通同步。</b> 分批导入四类日志，跳过应用层 I/O 限速；PG 只读、内存、磁盘及宿主硬限速保护仍生效。analytics-site 服务需要保持运行。</div>
   <fieldset disabled={active||pending||status?.mode!=='mirror'} className="min-w-0 space-y-4">
    <div className="grid gap-3 sm:grid-cols-2">
     <label className="flex min-w-0 flex-col gap-1.5"><span className="text-xs font-medium text-muted">起始日期（北京时间）</span><input type="date" className={fieldClass} value={from} onChange={e=>setFrom(e.target.value)}/></label>
     <label className="flex min-w-0 flex-col gap-1.5"><span className="text-xs font-medium text-muted">截止日期（不含当天）</span><input type="date" className={fieldClass} value={to} onChange={e=>setTo(e.target.value)}/></label>
    </div>
    <div className="flex flex-wrap items-end gap-3">
     <label className="flex min-w-0 flex-1 flex-col gap-1.5 sm:max-w-[230px]"><span className="text-xs font-medium text-muted">每批最大行数</span><input type="number" min={1} max={10000} step={1} className={fieldClass} value={batch} onChange={e=>setBatch(e.target.value)}/></label>
     <div className="flex gap-1.5">{[1000,5000,10000].map(n=><button key={n} type="button" onClick={()=>setBatch(String(n))} className={'rounded-lg border px-3 py-2.5 text-xs font-medium '+(batch===String(n)?'border-teal-600 bg-teal-50 text-accent':'border-line bg-white text-muted')}>{fmt(n)}</button>)}</div>
    </div>
   </fieldset>
   <div className="flex flex-wrap items-center justify-between gap-3 border-y border-line py-3 text-sm">
    <div className="text-muted">范围 <b className="text-ink num">{valid?days+' 天':'—'}</b><span className="mx-3 text-slate-300">|</span>4 类日志<span className="mx-3 text-slate-300">|</span>应用层 IO <b className="text-ink">不限速</b></div>
    <Btn primary icon="database" disabled={!eligible} onClick={()=>{setAck(false);setConfirm('start')}}>开始批量导入</Btn>
   </div>
   {rangeError&&<p className="text-xs text-rose-700">{rangeError}</p>}
   {!active&&status?.mode==='mirror'&&(!sync.paused||sync.running)&&<p className="text-xs text-muted">{sync.paused?'等待当前同步轮次结束后即可导入。':'请使用上方「暂停同步」按钮，确认维护窗口后再开始。'}</p>}
   {status?.mode!=='mirror'&&<p className="text-xs text-muted">演示模式不支持历史批量导入。</p>}
   {job&&<div data-testid="bulk-import-progress" className="overflow-hidden rounded-lg border border-line">
    <div className="flex flex-wrap items-center justify-between gap-3 bg-slate-50 px-4 py-3">
     <div><div className="flex flex-wrap items-center gap-2"><b>最近批量任务</b><span data-testid="bulk-job-state"><Badge tone={job.state==='success'?'good':job.state==='failed'?'bad':'warn'}>{states[job.state]||job.state}</Badge></span></div><p className="mt-1 text-xs text-muted">{dateAt(job.from)} 至 {dateAt(job.to)}（不含） · 每批 {fmt(job.batch_size)} 行</p></div>
     {active&&<Btn danger disabled={pending||job.state==='stopping'} onClick={()=>setConfirm('stop')}>{job.state==='stopping'?'正在停止…':'停止导入'}</Btn>}
    </div>
    <div className="grid grid-cols-2 gap-3 border-y border-line px-4 py-4 sm:grid-cols-4">
     {[['累计导入',fmt(job.rows),'行'],['最近批次速度',speed,speed==='等待下一批'||speed==='—'?'':'行/秒'],['已耗时',elapsedText(elapsed),''],['已完成类别',job.completed_kinds+' / 4','']].map(([label,value,unit])=><div key={label} data-testid={label==='累计导入'?'bulk-job-rows':undefined}><div className="text-xs text-muted">{label}</div><div className="num mt-1 text-lg font-semibold break-words">{value}<span className="ml-1 text-xs font-normal text-muted">{unit}</span></div></div>)}
    </div>
    <div className="px-4 py-3">
     <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">{kinds.map((label,i)=>{const done=i<job.completed_kinds,running=active&&i===current;return <div key={label} className={'rounded-md border px-3 py-2 '+(done?'border-emerald-200 bg-emerald-50':running?'border-teal-300 bg-teal-50':'border-line bg-white')}><div className="flex justify-between gap-1 text-xs"><span>{label}</span><span className={done||running?'text-accent':'text-muted'}>{done?'完成':running?'处理中':i===current&&job.state==='stopped'?'已停止':i===current&&job.state==='failed'?'失败':'待处理'}</span></div><div className="num mt-1 font-semibold">{fmt(job.kind_rows?.[i]||0)} 行</div></div>})}</div>
     <p className="mt-3 text-xs leading-5 text-muted">{active?(current>=0?'当前游标：'+timeAt(job.cursor_unix):job.completed_kinds===4?'正在发布最终覆盖范围与水位':'正在检查 PG 数据源'):'结束时间：'+timeAt(job.finished)} · 已提交 {fmt(job.pages)} 批。行数包括已存在的重复扫描记录；源总行数未预先统计，不显示估算百分比。</p>
     {job.error&&<p role="alert" className="mt-2 break-all text-sm text-rose-700">{job.error}</p>}
     {['stopped','failed'].includes(job.state)&&<p className="mt-2 text-xs text-amber-800">已提交批次保留，重跑相同区间会去重；未完整扫描的范围不会推进同步水位。</p>}
     {!active&&job.state==='success'&&<p className="mt-2 text-xs text-emerald-700">已结束。请核对覆盖范围及查询结果，再手动恢复普通同步。</p>}
    </div>
   </div>}
   <p className="text-xs leading-5 text-muted">任务在服务端运行，刷新或离开页面不影响导入；停止请求会等待当前工作安全退出。服务重启不会自动续跑，已提交的数据仍保留。</p>
  </div>
  {confirm&&<Modal title={confirm==='start'?'确认历史批量导入':'停止历史批量导入'} onClose={()=>setConfirm(null)}>
   <div className="space-y-4"><p className="text-sm leading-6 text-muted">{confirm==='start'?'将扫描 '+from+' 至 '+to+'（不含截止日）共 '+days+' 天的四类日志，每批最多 '+fmt(batchNumber)+' 行。导入不受应用层 IO 限速。':'将请求取消正在运行的任务，已经提交的批次不会回滚，普通同步仍保持暂停。'}</p>
   {confirm==='start'&&<label className="flex items-start gap-2 rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm"><input className="mt-1" type="checkbox" checked={ack} onChange={e=>setAck(e.target.checked)}/>我已确认业务处于停服维护窗口，普通同步已暂停。</label>}
   <div className="flex flex-wrap justify-end gap-2"><Btn onClick={()=>setConfirm(null)}>取消</Btn><Btn primary={confirm==='start'} danger={confirm==='stop'} disabled={pending||confirm==='start'&&(!ack||!eligible)} onClick={()=>perform(confirm)}>{confirm==='start'?'确认并启动':'确认停止'}</Btn></div></div>
  </Modal>}
 </section>
}
