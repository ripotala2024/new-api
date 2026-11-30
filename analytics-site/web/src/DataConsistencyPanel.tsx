import React,{useEffect,useRef,useState} from 'react'
import DateRangePicker from './DateRangePicker'
import {queryJobErrors} from './QueryMaintenance'
type Obj=Record<string,any>
const day=(n=0)=>new Date(Date.now()+8*3600000+n*86400000).toISOString().slice(0,10)
const active=(j:Obj|null)=>!!j&&['queued','running','canceling'].includes(j.state)
const labels:Obj={common:'使用日志',login:'登录日志',drawing:'绘图日志',task:'任务日志'}
const fmt=(n:number)=>Number(n||0).toLocaleString('zh-CN')
export default function DataConsistencyPanel({status,api,post,reload,reportError,toast,Panel,Btn,Badge}:any){
 const [range,setRange]=useState(()=>({start:day(-7),end:day()}))
 const [quiet,setQuiet]=useState(false),[job,setJob]=useState<Obj|null>(null),[busy,setBusy]=useState(false),[onlyDiff,setOnlyDiff]=useState(true)
 const mounted=useRef(true),ticket=useRef(0)
 const sync=status?.sync||{}
 const canStart=status?.mode==='mirror'&&!!status?.snapshot?.snapshot_id&&sync.paused&&!sync.running&&!sync.bulk_checkpoint&&!sync.pg_maintenance_hold&&quiet&&!busy&&!active(job)&&range.start<range.end&&range.end<=day()
 useEffect(()=>{
  mounted.current=true
  let stopped=false,timer:ReturnType<typeof setTimeout>|undefined
  const poll=async()=>{
   const t=++ticket.current
   try{
    const all:Obj[]=await api('/query-jobs')
    const latest=all.filter(j=>j.operation==='data-consistency').sort((a,b)=>b.started-a.started)[0]
    if(latest){
     const current=await api('/query-jobs/'+latest.id)
     if(!stopped&&ticket.current===t)setJob(current)
    }
   }catch(e:any){if(!stopped&&ticket.current===t)reportError(e.message)}
   finally{if(!stopped)timer=setTimeout(poll,2000)}
  }
  void poll();return()=>{stopped=true;mounted.current=false;clearTimeout(timer);ticket.current++}
 },[])
 async function run(){
  if(!canStart)return
  setBusy(true);ticket.current++
  try{const j=await post('/admin/data-consistency/check',{from_date:range.start,to_date:range.end,quiet_confirmed:quiet});if(mounted.current){ticket.current++;setJob(j);toast('已提交只读数据一致性检查')}}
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
 const result=job?.result
 const stale=result&&result.snapshot_id!==status?.snapshot?.snapshot_id
 const match=(d:Obj)=>d.covered&&!d.missing&&!d.local_only&&!d.changed&&!d.pg_duplicates&&d.pg_rows===d.local_rows
 return <Panel title="PG / DuckDB 数据一致性" extra={<Badge>只读检查</Badge>}>
  <div className="p-5 space-y-4" data-testid="data-consistency">
   <p className="text-sm leading-6 text-muted">逐日比较使用、登录、绘图、任务四类日志的逻辑身份和规范化内容指纹。只检查，不修改 PG 或本地数据；PG 查不到的记录可能已超过保留期限，不能据此删除历史。</p>
   <DateRangePicker dateOnly value={range} onChange={setRange} disabled={busy||active(job)}/>
   <label className="flex items-start gap-2 text-sm"><input type="checkbox" checked={quiet} disabled={busy||active(job)} onChange={e=>setQuiet(e.target.checked)}/>已暂停普通同步，并确认目标 PG 在检查期间停止业务写入、归档与清理；核实源数据保留范围。</label>
   <div className="flex items-center gap-3"><Btn primary disabled={!canStart} onClick={run}>检查历史数据</Btn>{active(job)&&<Btn danger disabled={busy||job?.state==='canceling'} onClick={cancel}>取消检查</Btn>}<span className="text-xs text-muted">北京时间完整自然日，结束日期不含在内。</span></div>
   {job&&<div className="rounded-lg border border-line p-3 space-y-2"><div className="flex justify-between gap-2"><b>检查任务 · {({queued:'排队中',running:'检查中',canceling:'取消中',success:'已完成',failed:'失败',canceled:'已取消'} as Obj)[job.state]||job.state}</b><span className="text-sm">{job.done||0} / {job.total||'—'} 日期类别</span></div>{job.total>0&&<div className="h-2 rounded bg-slate-100 overflow-hidden"><div className="h-full bg-teal-600" style={{width:Math.min(100,100*job.done/job.total)+'%'}}/></div>}{job.error&&<p className="text-xs text-muted">{queryJobErrors[job.error]||job.error}</p>}</div>}
   {result&&<div className="space-y-3">
    <div className="flex flex-wrap items-center gap-3"><Badge tone={stale?'warn':result.all_matched?'good':'bad'}>{stale?'旧快照检查结果':result.all_matched?'本次比较全部匹配':'存在差异或覆盖不足'}</Badge><span>匹配日期 {result.matched_days} / {result.total_days}</span><label className="ml-auto flex gap-2 text-sm"><input type="checkbox" checked={onlyDiff} onChange={e=>setOnlyDiff(e.target.checked)}/>仅看差异</label></div>
    <p className="text-xs text-muted break-all">快照 {result.snapshot_id} · {result.from_date} 至 {result.to_date}（不含）。报告只代表本次读取时的比较，不等于全库统一事务或切流验收。</p>
    <div className="overflow-auto max-h-[65vh]"><table><thead><tr><th>日期</th><th>类别</th><th>PG 逻辑行</th><th>本地逻辑行</th><th>本地缺失</th><th>仅本地</th><th>内容不同</th><th>PG 重复</th><th>状态</th></tr></thead><tbody>{result.days.filter((d:Obj)=>!onlyDiff||!match(d)).map((d:Obj)=><tr key={d.date+':'+d.kind}><td>{d.date}</td><td>{labels[d.kind]}</td><td>{fmt(d.pg_rows)}</td><td>{fmt(d.local_rows)}</td><td>{fmt(d.missing)}</td><td>{fmt(d.local_only)}</td><td>{fmt(d.changed)}</td><td>{fmt(d.pg_duplicates)}</td><td><Badge tone={match(d)?'good':'warn'}>{!d.covered?'覆盖不足':match(d)?'匹配':'有差异'}</Badge></td></tr>)}</tbody></table></div>
    <p className="text-xs text-muted">差异日期可先核实源保留范围，再通过历史导入补录缺失。仅本地记录及跨日变动需人工核实；本页不提供自动删除。</p>
   </div>}
  </div>
 </Panel>
}
