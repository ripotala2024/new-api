import React,{useEffect,useRef,useState} from 'react'
import DateRangePicker from './DateRangePicker'
import {queryJobErrors} from './QueryMaintenance'
type Obj=Record<string,any>
const day=(n=0)=>new Date(Date.now()+8*3600000+n*86400000).toISOString().slice(0,10)
const active=(j:Obj|null)=>!!j&&['queued','running','canceling'].includes(j.state)
const labels:Obj={common:'使用日志',login:'登录日志',drawing:'绘图日志',task:'任务日志'}
const fmt=(n:number)=>Number(n||0).toLocaleString('zh-CN')
export default function DataConsistencyPanel({status,api,post,reload,reportError,toast,Panel,Btn,Badge,Modal}:any){
 const [range,setRange]=useState(()=>({start:day(-7),end:day()}))
 const [quiet,setQuiet]=useState(false),[job,setJob]=useState<Obj|null>(null),[busy,setBusy]=useState(false),[onlyDiff,setOnlyDiff]=useState(true)
 const [selection,setSelection]=useState<Obj[]|null>(null),[picked,setPicked]=useState<string[]>([]),[retention,setRetention]=useState(false),[backup,setBackup]=useState(false),[repairQuiet,setRepairQuiet]=useState(false)
 const [checkpoint,setCheckpoint]=useState<Obj|null>(null)
 const mounted=useRef(true),ticket=useRef(0)
 const sync=status?.sync||{}
 const canStart=status?.mode==='mirror'&&!!status?.snapshot?.snapshot_id&&sync.paused&&!sync.running&&!sync.bulk_checkpoint&&!sync.pg_maintenance_hold&&quiet&&!busy&&!active(job)&&range.start<range.end&&range.end<=day()
 useEffect(()=>{
  mounted.current=true
  let stopped=false,timer:ReturnType<typeof setTimeout>|undefined
  const poll=async()=>{
   const t=++ticket.current
   try{
    const saved=await api('/admin/data-consistency/checkpoint')
    if(!stopped&&ticket.current===t)setCheckpoint(saved.checkpoint||null)
    const all:Obj[]=await api('/query-jobs')
    const latest=all.filter(j=>j.operation==='data-consistency'||j.operation==='data-consistency-repair').sort((a,b)=>Number(active(b))-Number(active(a))||b.started-a.started)[0]
    if(latest){
     const current=await api('/query-jobs/'+latest.id)
     if(!stopped&&ticket.current===t)setJob(current)
    }else if(!stopped&&ticket.current===t){setJob(null)}
   }catch(e:any){if(!stopped&&ticket.current===t)reportError(e.message)}
   finally{if(!stopped)timer=setTimeout(poll,2000)}
  }
  void poll();return()=>{stopped=true;mounted.current=false;clearTimeout(timer);ticket.current++}
 },[])
 const savedReport=checkpoint?.report
 const canResume=!!savedReport&&!savedReport.finished_at&&savedReport.snapshot_id===status?.snapshot?.snapshot_id&&sync.paused&&!sync.running&&!sync.bulk_checkpoint&&!sync.pg_maintenance_hold&&quiet&&!busy&&!active(job)
 async function run(resume=false){
  if(resume?!canResume:!canStart)return
  setBusy(true);ticket.current++
  try{const j=await post('/admin/data-consistency/check',{from_date:resume?savedReport.from_date:range.start,to_date:resume?savedReport.to_date:range.end,quiet_confirmed:quiet,...(resume?{resume_id:savedReport.audit_id}:{})});if(mounted.current){ticket.current++;setJob(j);toast('已提交只读数据一致性检查')}}
  catch(e:any){if(mounted.current)reportError(e.message)}
  finally{if(mounted.current)setBusy(false)}
 }
 async function cancel(){
  if(!job||!active(job)||busy)return
  setBusy(true)
  try{const j=await post('/query-jobs/'+job.id+'/cancel',{});if(mounted.current){ticket.current++;setJob(j);toast('已请求取消检查')}}
  catch(e:any){if(mounted.current)reportError(e.message)}
  finally{if(mounted.current)setBusy(false)}
 }
 const result=job?.operation==='data-consistency'&&job?.state==='success'?job.result:savedReport?.finished_at?savedReport:null
 const repairResult=job?.operation==='data-consistency-repair'&&job.state==='success'?job.result:null
 const stale=result&&result.snapshot_id!==status?.snapshot?.snapshot_id
 const repairAllowed=!!result&&!stale&&sync.paused&&!sync.running&&!sync.bulk_checkpoint&&!sync.pg_maintenance_hold&&!active(job)&&!busy
 const eligible=(d:Obj)=>d.covered&&d.pg_rows>0&&!d.pg_duplicates&&(d.missing||d.local_only||d.changed||d.pg_rows!==d.local_rows)
 const keyOf=(d:Obj)=>d.date+':'+d.kind
 const chosen:Obj[]=(result?.days||[]).filter((d:Obj)=>eligible(d)&&picked.includes(keyOf(d)))
 useEffect(()=>{setPicked([])},[result?.audit_id,result?.snapshot_id])
 function confirmRepair(rows:Obj[]){setRetention(false);setBackup(false);setRepairQuiet(false);setSelection(rows)}
 async function repair(){
  if(!selection||!repairAllowed||!retention||!backup||!repairQuiet)return
  setBusy(true);ticket.current++
  try{const j=await post('/admin/data-consistency/repair',{audit_job_id:job?.id,audit_id:result.audit_id,partitions:selection.map(d=>({date:d.date,kind:d.kind})),quiet_confirmed:repairQuiet,retention_confirmed:retention,backup_confirmed:backup,ack:'replace-local-day'});if(mounted.current){ticket.current++;setJob(j);setSelection(null);toast('已提交异常分区重建任务')}}catch(e:any){if(mounted.current)reportError(e.message)}finally{if(mounted.current)setBusy(false)}
 }
 const match=(d:Obj)=>d.covered&&!d.missing&&!d.local_only&&!d.changed&&!d.pg_duplicates&&d.pg_rows===d.local_rows
 return <Panel title="PG / DuckDB 数据一致性" extra={<Badge>只读核对 · 授权修复</Badge>}>
  <div className="p-5 space-y-4" data-testid="data-consistency">
   <p className="text-sm leading-6 text-muted">逐日比较使用、登录、绘图、任务四类日志的逻辑身份和规范化内容指纹。检查本身不修改 PG 或本地数据；PG 查不到的记录可能已超过保留期限，不能据此删除历史。</p>
   <DateRangePicker dateOnly value={range} onChange={setRange} disabled={busy||active(job)}/>
   <label className="flex items-start gap-2 text-sm"><input type="checkbox" checked={quiet} disabled={busy||active(job)} onChange={e=>setQuiet(e.target.checked)}/>已暂停普通同步，并确认目标 PG 在检查期间停止业务写入、归档与清理；核实源数据保留范围。</label>
   <div className="flex items-center gap-3"><Btn primary disabled={!canStart} onClick={()=>run()}>重新检查历史数据</Btn>{savedReport&&!savedReport.finished_at&&<Btn disabled={!canResume} onClick={()=>run(true)}>继续上次检查</Btn>}{active(job)&&<Btn danger disabled={busy||job?.state==='canceling'} onClick={cancel}>取消任务</Btn>}<span className="text-xs text-muted">北京时间完整自然日，结束日期不含在内。</span></div>
   {savedReport&&!savedReport.finished_at&&<p className="text-xs text-muted">已保存断点：{savedReport.from_date} 至 {savedReport.to_date}（不含），{savedReport.days?.length||0} / {savedReport.total_days*4} 日期类别。{savedReport.snapshot_id!==status?.snapshot?.snapshot_id?'快照已变化，不可继续；请重新检查。':'续跑前请确认目标 PG 自上次检查以来仍未写入或清理。'}</p>}
   {job&&<div className="rounded-lg border border-line p-3 space-y-2"><div className="flex justify-between gap-2"><b>{job.operation==='data-consistency-repair'?'修复任务':'检查任务'} · {({queued:'排队中',running:'检查中',canceling:'取消中',success:'已完成',failed:'失败',canceled:'已取消'} as Obj)[job.state]||job.state}</b><span className="text-sm">{job.done||0} / {job.total||'—'} {job.operation==='data-consistency-repair'?'阶段':'日期类别'}</span></div>{job.total>0&&<div className="h-2 rounded bg-slate-100 overflow-hidden"><div className="h-full bg-teal-600" style={{width:Math.min(100,100*job.done/job.total)+'%'}}/></div>}{job.error&&<p className="text-xs text-muted">{queryJobErrors[job.error]||job.error}</p>}</div>}
   {result&&<div className="space-y-3">
    <div className="flex flex-wrap items-center gap-3"><Badge tone={stale?'warn':result.all_matched?'good':'bad'}>{stale?'旧快照检查结果':result.all_matched?'本次比较全部匹配':'存在差异或覆盖不足'}</Badge><span>匹配日期 {result.matched_days} / {result.total_days}</span><label className="ml-auto flex gap-2 text-sm"><input type="checkbox" checked={onlyDiff} onChange={e=>setOnlyDiff(e.target.checked)}/>仅看差异</label></div>
    <p className="text-xs text-muted break-all">快照 {result.snapshot_id} · {result.from_date} 至 {result.to_date}（不含）。报告只代表本次读取时的比较，不等于全库统一事务或切流验收。{result.resumed?' 本报告包含断点续跑前的检查结果。':''}</p>
    <div className="overflow-auto max-h-[65vh]"><table><thead><tr><th>选择</th><th>日期</th><th>类别</th><th>PG 逻辑行</th><th>本地逻辑行</th><th>本地缺失</th><th>仅本地</th><th>内容不同</th><th>PG 重复</th><th>状态</th><th>操作</th></tr></thead><tbody>{result.days.filter((d:Obj)=>!onlyDiff||!match(d)).map((d:Obj)=><tr key={keyOf(d)}><td>{eligible(d)&&<input type="checkbox" aria-label={'选择 '+d.date+' '+labels[d.kind]} disabled={!repairAllowed||!picked.includes(keyOf(d))&&chosen.length>=8} checked={picked.includes(keyOf(d))} onChange={e=>setPicked(old=>e.target.checked?[...old,keyOf(d)]:old.filter(k=>k!==keyOf(d)))}/>}</td><td>{d.date}</td><td>{labels[d.kind]}</td><td>{fmt(d.pg_rows)}</td><td>{fmt(d.local_rows)}</td><td>{fmt(d.missing)}</td><td>{fmt(d.local_only)}</td><td>{fmt(d.changed)}</td><td>{fmt(d.pg_duplicates)}</td><td><Badge tone={match(d)?'good':'warn'}>{!d.covered?'覆盖不足':match(d)?'匹配':'有差异'}</Badge></td><td>{!match(d)&&d.covered&&d.pg_rows>0&&!d.pg_duplicates?<Btn disabled={!repairAllowed} onClick={()=>confirmRepair([d])}>重建此分区</Btn>:'—'}</td></tr>)}</tbody></table></div>
    <div className="flex flex-wrap gap-2 items-center"><Btn danger disabled={!repairAllowed||!chosen.length||chosen.length>8} onClick={()=>confirmRepair(chosen)}>联合重建所选分区（{chosen.length}/8）</Btn><span className="text-xs text-muted">一次原子发布，跨日移动必须选择相关日期。</span></div>
    <p className="text-xs text-muted">差异日期可先核实源保留范围，再通过历史导入补录缺失。仅本地记录及跨日变动需人工核实。重建必须重新确认源保留范围，原快照保留；空源、重复身份及跨日冲突拒绝自动修复。</p>
   </div>}
   {repairResult&&<p className="text-sm text-muted">已发布修复快照 {repairResult.snapshot_id}，{repairResult.partitions||1} 个分区 · {fmt(repairResult.rows)} 行。请重新检查差异。</p>}
   {selection&&<Modal title="确认重建异常分区" onClose={()=>setSelection(null)}><div className="space-y-3 text-sm"><p>联合重建 {selection.length} 个分区，以目标 PG 的 {fmt(selection.reduce((n,d)=>n+Number(d.pg_rows),0))} 条逻辑记录替换。仅本地 {fmt(selection.reduce((n,d)=>n+Number(d.local_only),0))} 条将不再被新快照引用，原文件与旧快照保留。</p><div className="max-h-40 overflow-auto text-xs">{selection.map(d=><p key={keyOf(d)}>{d.date} · {labels[d.kind]}</p>)}</div><label className="flex gap-2"><input type="checkbox" checked={retention} onChange={e=>setRetention(e.target.checked)}/>已确认该自然日完整保留于目标 PG，不存在归档、过期删除或其他保留缺口。</label><label className="flex gap-2"><input type="checkbox" checked={backup} onChange={e=>setBackup(e.target.checked)}/>已验证当前快照备份和回退方案。</label><label className="flex gap-2"><input type="checkbox" checked={repairQuiet} onChange={e=>setRepairQuiet(e.target.checked)}/>已暂停分析站同步，并停止目标 PG 业务写入、归档及清理。</label><div className="flex justify-end gap-2"><Btn onClick={()=>setSelection(null)}>取消</Btn><Btn danger disabled={!repairAllowed||!retention||!backup||!repairQuiet} onClick={repair}>确认重建</Btn></div></div></Modal>}
  </div>
 </Panel>
}
