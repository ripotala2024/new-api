import React,{useEffect,useRef,useState} from 'react'
import {waitForQueryJob,JobProgress} from './QueryMaintenance'

type Day={date:string;covered:boolean;rows:number;unknown:number;pg_checked:number;pg_matched:number}
type Result={snapshot_id:string;from_date:string;to_date:string;covered:boolean;identity_complete:boolean;cutover_ready:boolean;check_pg:boolean;probe_limit:number;rows:number;unknown:number;pg_checked:number;pg_matched:number;days:Day[]}
const fmt=(n:number)=>n.toLocaleString('zh-CN')

export default function SelfIdentityCheck({from,to,status,api,post,disabled,Btn,Badge}:any){
 const [checkPG,setCheckPG]=useState(false),[result,setResult]=useState<Result|null>(null),[job,setJob]=useState<any>(null)
 const [busy,setBusy]=useState(false),[error,setError]=useState('')
 const controller=useRef<AbortController|null>(null)
 useEffect(()=>()=>{const c=controller.current;controller.current=null;c?.abort()},[])
 const stale=!!result&&(result.snapshot_id!==status?.snapshot?.snapshot_id||result.from_date!==from||result.to_date!==to)
 async function run(){
  if(controller.current||disabled)return
  const c=new AbortController();controller.current=c;setBusy(true);setError('');setResult(null);setJob(null)
  try{
   const value=await waitForQueryJob(api,(_path:string,body:any)=>post('/admin/self-ranking/identity-check',body),{from_date:from,to_date:to,check_pg:checkPG},setJob,()=>controller.current===c,c.signal)
   if(controller.current===c&&value)setResult(value as Result)
  }catch(e:any){if(!c.signal.aborted&&controller.current===c)setError(e.message||'完整性检查失败')}
  finally{if(controller.current===c){controller.current=null;setBusy(false);setJob(null)}}
 }
 return <section data-testid="self-identity-check" className="rounded-lg border border-line p-4 space-y-3">
  <div className="flex flex-wrap items-start justify-between gap-3">
   <div><h4 className="font-semibold text-sm">个人排行 · 原始请求 ID 完整性</h4><p className="mt-1 text-xs text-muted">沿用上方日期范围：{from} 至 {to}（不含）。仅检查最新有效的消费与错误日志。</p></div>
   <Btn disabled={busy||disabled} onClick={run}>{busy?'检查中…':'检查原始 ID'}</Btn>
  </div>
  <label className="flex items-start gap-2 text-xs leading-5 text-muted"><input type="checkbox" checked={checkPG} disabled={busy} onChange={e=>setCheckPG(e.target.checked)}/>同时核对 PG 中最多 10,000 条缺失记录的物理 ID（只读，分批主键查询）。未匹配不等于已删除；未核对的记录仍为未知。</label>
  <p className="text-xs leading-5 text-muted">检查前暂停普通同步、等待当前任务结束并完成导入断点。若发现缺失，使用上方相同日期范围的历史批量导入从头重放；仅补建预聚合无效。重放后必须重新检查，并在隔离镜像完成接口逐字段对账。</p>
  {busy&&job&&<JobProgress job={job} onCancel={()=>controller.current?.abort()}/>}
  {busy&&!job&&<button type="button" className="text-xs text-accent" onClick={()=>controller.current?.abort()}>取消等待</button>}
  {error&&<p role="alert" className="text-sm text-rose-700">{error}</p>}
  {result&&<div className="space-y-3">
   <div className="flex flex-wrap items-center gap-2"><Badge tone={stale?'warn':result.identity_complete?'good':'bad'}>{stale?'结果已过期':result.identity_complete?'原始 ID 检查通过':'存在缺失或覆盖不足'}</Badge><Badge tone="warn">尚未通过切流验收</Badge></div>
   <p className="text-xs break-all text-muted">快照：{result.snapshot_id} · {result.from_date} 至 {result.to_date}（不含）</p>
   <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 text-sm">
    {([['有效日志',result.rows],['原始 ID 缺失',result.unknown],['PG 已匹配',result.check_pg?result.pg_matched:null],['PG 未确认/未核对',result.check_pg?result.unknown-result.pg_matched:null]] as const).map(([label,n])=><div key={label}><div className="text-xs text-muted">{label}</div><b className="tabular-nums">{n===null?'—':fmt(n)}</b></div>)}
   </div>
   {!result.covered&&<p role="alert" className="text-xs text-amber-800">所选窗口超出已发布覆盖水位。零缺失不代表该窗口完整。</p>}
   {stale&&<p className="text-xs text-amber-800">快照或日期已经变化，请重新检查；不要使用旧结果决定切流。</p>}
   <div className="max-h-72 overflow-auto"><table><thead><tr><th>日期</th><th>覆盖</th><th>有效日志</th><th>缺失</th>{result.check_pg&&<><th>PG 已匹配</th><th>未匹配</th><th>未核对</th></>}</tr></thead><tbody>{result.days.map(d=><tr key={d.date}><td>{d.date}</td><td>{d.covered?'已覆盖':'未覆盖'}</td><td>{fmt(d.rows)}</td><td className={d.unknown?'text-rose-700':''}>{fmt(d.unknown)}</td>{result.check_pg&&<><td>{fmt(d.pg_matched)}</td><td>{fmt(d.pg_checked-d.pg_matched)}</td><td>{fmt(d.unknown-d.pg_checked)}</td></>}</tr>)}</tbody></table></div>
   <p className="text-xs leading-5 text-muted">真实 NULL、空字符串及包含空白的原始 ID 不属于缺失。即便全部通过，本检查也不证明 PG 源无删除、跨站身份可信或统计字段完全一致。</p>
  </div>}
 </section>
}
