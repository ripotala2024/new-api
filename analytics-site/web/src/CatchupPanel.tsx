import React,{useState,useEffect,useRef} from 'react'
import CatchupTuning from './CatchupTuning'
const stamp=(n:number)=>n?new Date(n*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'

export default function CatchupPanel({status,active,pending,reload,post,reportError,toast,Btn,Badge,Modal}:any){
 const [pgTimeout,setPGTimeout]=useState('60')
 const [rate,setRate]=useState('4'),[batch,setBatch]=useState('5000'),[auto,setAuto]=useState(true),[confirm,setConfirm]=useState(false),[busy,setBusy]=useState(false)
 const lock=useRef(false)
 const sync=status?.sync||{},cp=sync.bulk_checkpoint
 const snapshot=status?.snapshot||{},lag=Number(status?.lag_seconds??-1)
 const resume=!!cp?.catchup
 const stable=status?.memory_recovery?.strategy==='stable'
 useEffect(()=>{
  if(cp?.catchup){setPGTimeout(String(cp.source_timeout_seconds||60));setRate(String(cp.io_bytes_per_second/1e6));setBatch(String(cp.batch_size));setAuto(!!cp.auto_resume)}else if(status?.catchup_defaults){setRate(String(status.catchup_defaults.io_bytes_per_second/1e6));setBatch(String(status.catchup_defaults.batch_size))}
 },[cp?.id,status?.catchup_defaults?.io_bytes_per_second,status?.catchup_defaults?.batch_size])
 const from=resume?cp.from:Math.max(snapshot.coverage_start||0,(snapshot.data_as_of||0)-3600)
 // Server freezes exact cutoff and rechecks snapshot during reservation.
 const to=resume?cp.to:Math.min(Math.floor(Date.now()/1000)-2,from+365*86400)
 const valid=Number.isInteger(Number(pgTimeout))&&Number(pgTimeout)>=5&&Number(pgTimeout)<=120&&Number(rate)>=1&&Number(rate)<=16&&Number.isInteger(Number(rate)*1e6)&&Number.isInteger(Number(batch))&&Number(batch)>=1&&Number(batch)<=10000
 const ready=status?.mode==='mirror'&&!!snapshot.snapshot_id&&sync.paused&&!sync.running&&!active&&!pending&&!busy&&(!cp||resume)&&valid&&(resume||lag>=60)
 async function start(){
  if(!ready||lock.current)return
  lock.current=true;setBusy(true);setConfirm(false)
  try{
   await post('/admin/catchup/start',{io_bytes_per_second:Number(rate)*1e6,batch_size:Number(batch),source_timeout_seconds:Number(pgTimeout),auto_resume:auto,...(resume?{resume_id:cp.id}:{})})
   await reload();toast(resume?'快速追平已从断点继续':'快速追平任务已启动')
  }catch(e:any){reportError(e.message);await reload()}finally{lock.current=false;setBusy(false)}
 }
 return <section data-testid="catchup-panel" className="rounded-lg border border-teal-200 bg-teal-50/40 p-4 space-y-3">
  <div className="flex flex-wrap justify-between items-start gap-2"><div><h4 className="text-sm font-semibold">限速快速追平</h4><p className="mt-1 text-xs text-muted">备份恢复或服务停机后的增量补齐；无需手动输入历史日期。</p></div><Badge tone={resume?'warn':lag>=21600?'warn':'neutral'}>{resume?'存在持久化断点':lag>=21600?'积压超过 6 小时':lag>=60?'存在积压':'无需追平 / 未初始化'}</Badge></div>
  <div className="grid gap-3 text-sm sm:grid-cols-2"><div><div className="text-xs text-muted">已发布数据水位</div><b>{stamp(snapshot.data_as_of)}</b></div><div><div className="text-xs text-muted">{resume?'冻结目标水位':'预计追平目标（服务端启动时确定）'}</div><b>{snapshot.snapshot_id?stamp(to):'—'}</b></div></div>
  <p className="text-xs leading-5 text-muted">扫描起点 {snapshot.snapshot_id?stamp(from):'—'}（默认向前重叠 1 小时）。每批仅拉取有界 PG 只读数据，明细分批提交；按任务更新时间额外补齐早期提交的任务，全部扫描完成后按日集中重建。普通同步保持暂停，业务是否继续运行需依据生产资源验证。</p>
  <div className="grid gap-3 sm:grid-cols-2">
   <label className="flex flex-col gap-1 text-xs text-muted">应用层估算 I/O（MB/s，1–16）<input type="number" min={1} max={16} step={1} className="rounded-lg border border-line bg-white p-2 text-sm" value={rate} disabled={active||busy} onChange={e=>setRate(e.target.value)}/></label>
   <label className="flex flex-col gap-1 text-xs text-muted">每批最大行数（1–10000）<input type="number" min={1} max={10000} step={1} className="rounded-lg border border-line bg-white p-2 text-sm" value={batch} disabled={active||busy} onChange={e=>setBatch(e.target.value)}/></label>
  </div>
  {stable&&<p className="text-xs text-muted">稳定优先：输入行数为请求上限，实际每页通常 ≤1,000 行；大积压且连续健康时逐级提升，最多 3,000 行 / 320 MB（仍受配置与容器上限约束）。I/O 限速不自动提高。</p>}
  {sync.catchup_tuning?.scope==='quick'&&<CatchupTuning sync={sync} compact/>}
  <label className="flex max-w-[230px] flex-col gap-1 text-xs text-muted">PG 单条语句超时（秒，5–120）<input aria-label="快速追平 PG 超时" type="number" min={5} max={120} step={1} className="rounded-lg border border-line bg-white p-2 text-sm" value={pgTimeout} disabled={active||busy} onChange={e=>setPGTimeout(e.target.value)}/></label>
  <div className="flex flex-wrap items-center justify-between gap-2"><label className="flex gap-2 text-sm"><input type="checkbox" checked={auto} disabled={active||busy} onChange={e=>setAuto(e.target.checked)}/>成功发布后自动恢复普通同步</label><Btn primary disabled={!ready} onClick={()=>setConfirm(true)}>{resume?'从断点继续追平':'开始限速追平'}</Btn></div>
  {active&&sync.bulk_import?.catchup&&sync.bulk_import?.auto_resume&&<p className="text-xs text-amber-800">本次追平已启用自动恢复，运行期间不能再次请求暂停普通同步。若需完成后保持暂停，请停止任务并从断点续跑时取消自动恢复，或完成后再暂停。停止请求如果恰逢最终发布，已提交数据仍保留，但普通同步不会自动恢复。</p>}
  {!sync.paused&&<p className="text-xs text-muted">普通同步已在自动追赶。如需加速，请先暂停并等待当前轮次结束。</p>}
  {cp&&!resume&&<p className="text-xs text-amber-800">已有历史导入断点，完成该断点后才能启动追平。</p>}
  <p className="text-xs leading-5 text-muted">继承当前容器及维护引擎预算；应用层限速估算 PG 页及写入明细，不是原生 DuckDB 重建的物理 I/O 硬限速。停止与失败时保留断点，不跳过积压。</p>
  {confirm&&<Modal title={resume?'确认恢复快速追平':'确认启动快速追平'} onClose={()=>setConfirm(false)}><div className="space-y-4"><p className="text-sm leading-6 text-muted">将按 {rate} MB/s 估算限速、请求每批最多 {batch} 条执行，{stable?'使用自适应临时预算（实际行数和内存可能低于请求上限）':'使用独立维护引擎预算'}。确认生产环境资源余量和宿主 I/O 硬限制，避免影响业务；完成后{auto?'自动':'手动'}恢复普通同步。</p><div className="flex justify-end gap-2"><Btn onClick={()=>setConfirm(false)}>取消</Btn><Btn primary disabled={!ready} onClick={start}>确认</Btn></div></div></Modal>}
 </section>
}
