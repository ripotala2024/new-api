import React,{useEffect,useRef,useState} from 'react'
import ErrorGovernancePanel from './ErrorGovernancePanel'

const root='/admin/error-governance'
type Obj=Record<string,any>
type Tab='overview'|'fingerprints'|'alerts'|'cleanup'
type Target={kind:'status'|'fingerprint',value:string}
type CodeCount={code:string,count:number}
type Bucket={stamp:number,code:string,count:number}
type Overview={id?:string,state:string,snapshot_id?:string,start:number,end:number,bucket_seconds:number,total:number,unknown:number,missing_fingerprint:number,distribution:CodeCount[],buckets:Bucket[],slices_done:number,slices_total:number,error?:string}
const tabs:{id:Tab,label:string}[]=[{id:'overview',label:'错误概览'},{id:'fingerprints',label:'指纹分析'},{id:'alerts',label:'告警管理'},{id:'cleanup',label:'清理管理'}]
const colors=['#b45309','#e11d48','#2563eb','#0f766e','#7c3aed','#0891b2','#64748b']
const other='__other__'
const label=(code:string)=>code==='unknown'?'未知状态码':code===other?'其他状态码':'HTTP '+code
const number=(n:any)=>typeof n==='number'?n.toLocaleString('zh-CN'):'—'
const date=(v:number,short=false)=>v>0?new Date(v*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',...(short?{}:{year:'numeric',second:'2-digit'}),hour12:false}):'—'
const asInput=(v:number)=>new Date((v+8*3600)*1000).toISOString().slice(0,16)
const fromInput=(v:string)=>Math.floor(Date.parse(v+'+08:00')/1000)
const field='min-w-0 rounded-lg border border-line bg-white px-3 py-2 text-sm'
const errors:Obj={ERROR_DRILLDOWN_CHANGED:'图表统计已变化，请重新查询概览后下钻',ERROR_DRILLDOWN_INVALID:'下钻范围无效，请重新选择',SNAPSHOT_EXPIRED:'原统计快照已过期，请重新查询概览',QUERY_RESULT_LIMIT:'归因组数超过安全预算，请选择更短的时间段',QUERY_QUEUE_FULL:'查询队列已满，请稍后重试',QUERY_JOB_EXPIRED:'下钻任务已过期，请重新选择',ERROR_ATTRIBUTION_BUSY:'已有统计任务，请等待或取消',ERROR_ATTRIBUTION_FAILED:'本地统计失败或达到资源预算，请缩小区间后重试',ERROR_ATTRIBUTION_TOO_MANY_BUCKETS:'统计维度过多，请缩小区间',ERROR_CLUSTER_NOT_COVERED:'区间超出完整本地快照，请检查同步范围',ERROR_GOVERNANCE_INVALID_WINDOW:'请选择有效时间范围（最多 31 天）',ERROR_ALERT_RULE_INVALID:'规则参数或目标无效',ERROR_ALERT_RULE_LIMIT:'最多保存 32 条告警规则',ERROR_ALERT_RULE_NOT_FOUND:'规则不存在，请刷新',ERROR_ALERT_STORAGE:'告警存储异常，已停止告警',ERROR_ALERT_UNAVAILABLE:'告警不可用，请检查数据源'}
const message=(e:any)=>errors[e?.code]||errors[e?.message]||e?.message||'请求失败'
function Notice({children}:any){return <div role="alert" className="rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-800">{children}</div>}
function groups(v:Overview){
 const out=v.distribution.slice(0,6).map((x,i)=>({...x,color:colors[i]}))
 const rest=v.distribution.slice(6).reduce((a,x)=>a+x.count,0)
 if(rest>0)out.push({code:other,count:rest,color:colors[6]})
 return out
}
function Distribution({view,selected,onSelect,onAlert,Panel,Btn}:any){
 const entries=groups(view),c=2*Math.PI*72
 let offset=0
 return <Panel title="HTTP 状态码分布">
  <div className="grid gap-5 p-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
   <div className="flex min-w-0 flex-col items-center justify-center">
    <svg viewBox="0 0 200 200" className="h-52 w-full max-w-[240px]" role="img" aria-label="HTTP 状态码错误日志占比环图">
     <circle cx="100" cy="100" r="72" fill="none" stroke="#e2e8f0" strokeWidth="27"/>
     {entries.map(g=>{const length=view.total?g.count/view.total*c:0,pos=offset;offset+=length;return <circle key={g.code} cx="100" cy="100" r="72" fill="none" stroke={g.color} strokeWidth="27" strokeDasharray={length+' '+c} strokeDashoffset={-pos} transform="rotate(-90 100 100)"><title>{label(g.code)}：{number(g.count)} 条</title></circle>})}
     <text x="100" y="91" textAnchor="middle" fill="#64748b" fontSize="12">错误日志</text><text x="100" y="112" textAnchor="middle" fill="#0f172a" fontSize={view.total>999999?16:20} fontWeight="700">{number(view.total)}</text>
    </svg>
    <div className="flex max-w-full flex-wrap justify-center gap-x-4 gap-y-2 text-xs">{entries.map(g=><span key={g.code} className="inline-flex items-center gap-1"><i className="h-2.5 w-2.5 rounded-sm" style={{background:g.color}}/>{label(g.code)} {view.total?(100*g.count/view.total).toFixed(1):'0.0'}%</span>)}</div>
   </div>
   <div className="min-w-0">
    <p className="mb-2 text-xs text-muted">点击状态码筛选趋势{onAlert?'，或创建对应告警规则':''}。</p>
    <div className="max-h-80 overflow-auto"><table className="ea-distribution"><thead><tr><th>状态码</th><th>次数</th><th>占比</th>{onAlert&&<th>操作</th>}</tr></thead><tbody>
    {view.distribution.map((x:CodeCount)=><tr key={x.code} className={selected===x.code?'bg-teal-50':''}><td><button className="font-medium text-teal-700 hover:underline" onClick={()=>onSelect(selected===x.code?'':x.code)}>{label(x.code)}</button></td><td className="num">{number(x.count)}</td><td>{view.total?(100*x.count/view.total).toFixed(1):'0.0'}%</td>{onAlert&&<td><Btn onClick={()=>onAlert({kind:'status',value:x.code})}>设告警</Btn></td>}</tr>)}
    </tbody></table>{!view.distribution.length&&<p className="p-4 text-sm text-muted">该区间没有错误日志。</p>}</div>
   </div>
  </div>
 </Panel>
}

type DrillRequest={overview_id:string,snapshot_id:string,code:string,start:number,end:number}
function ErrorDrilldown({request,api,post,Panel,Btn,onClose,active}:any){
 const [job,setJob]=useState<Obj|null>(null),[result,setResult]=useState<Obj|null>(null),[error,setError]=useState('')
 useEffect(()=>{
  if(!active)return
  let disposed=false,timer:ReturnType<typeof setTimeout>|undefined,jobID='',waiter='',released=false
  const controller=new AbortController()
  function release(){
   if(released||!jobID||!waiter)return
   released=true
   void api(root+'/drilldown/'+jobID+'/release',{method:'POST',body:JSON.stringify({waiter_id:waiter}),keepalive:true}).catch(()=>{})
  }
  async function poll(next:Obj){
   if(disposed){release();return}
   setJob(next)
   if(next.state==='success'){
    const v=next.result
    if(!v||v.snapshot_id!==request.snapshot_id||v.overview_id!==request.overview_id||v.code!==request.code||v.start!==request.start||v.end!==request.end){setError('下钻结果与所选图表范围不一致，请重新查询');return}
    setResult(v);return
   }
   if(next.state==='failed'||next.state==='canceled'){setError(next.state==='canceled'?'下钻已取消':errors[next.error]||'下钻计算失败，请缩小时间范围后重试');return}
   timer=setTimeout(async()=>{try{await poll(await api(root+'/drilldown/'+jobID+'?waiter_id='+encodeURIComponent(waiter),{signal:controller.signal}))}catch(e){if(!disposed)setError(message(e));release()}},900)
  }
  setJob(null);setResult(null);setError('')
  // Do not abort creation before the waiter is returned. Release only this
  // page's waiter even if the user switches tabs while creation is pending.
  void post(root+'/drilldown',request).then((next:Obj)=>{jobID=next.id||'';waiter=next.waiter_id||'';if(disposed){release();return}if(!jobID||!waiter)throw Error('下钻任务不可用');return poll(next)}).catch((e:any)=>{if(!disposed)setError(message(e));release()})
  return()=>{disposed=true;controller.abort();if(timer)clearTimeout(timer);release()}
 },[active,request])
 const isRunning=!result&&!error
 return <Panel title="错误来源下钻" extra={<Btn onClick={onClose}>{isRunning?'取消下钻':'关闭下钻'}</Btn>}>
  <div className="space-y-3 p-4" data-testid="error-drilldown">
   <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm"><strong>{request.code?label(request.code):'全部状态码'}</strong><span className="text-muted">{date(request.start)} — {date(request.end)}（北京时间，结束不含）</span>{result&&<strong>{number(result.total)} 条错误日志</strong>}</div>
   {error&&<Notice>{error}</Notice>}
   {isRunning&&<div className="space-y-2"><p role="status" className="text-sm text-muted">{job?.state==='queued'?'等待本地查询资源':'正在按分片汇总用户、令牌、渠道'}{job?.total>0?' · '+job.done+' / '+job.total:''}</p>{job?.total>0&&<progress className="h-3 w-full accent-teal-600" aria-label="错误来源下钻进度" value={job.done||0} max={job.total}/>}</div>}
   {result&&<><p className="text-xs text-muted">与所选趋势使用同一快照及错误码口径。每个维度独立统计，不能相加；按站点和数字 ID 归组，缺少 ID 的记录归为未归属。每个维度展示前100组及其他次数，不显示令牌密钥。</p>
    <div className="grid min-w-0 gap-3 xl:grid-cols-3">{[['users','用户'],['tokens','令牌'],['channels','渠道']].map(([key,title])=>{const group=result[key];return <section key={key} className="min-w-0 rounded-lg border border-line"><header className="flex items-center justify-between gap-2 border-b border-line p-3 text-sm"><strong>{title}</strong><span className="text-xs text-muted">{number(group.groups)} 组</span></header><div className="max-h-[420px] overflow-auto"><table className="w-full table-fixed"><thead><tr><th className="w-[58%]">{title} / ID</th><th>次数</th><th>占比</th></tr></thead><tbody>{group.items.map((v:Obj)=><tr key={v.site+':'+v.id}><td style={{whiteSpace:'normal',overflowWrap:'anywhere'}}><strong>{v.id==='0'?'未归属':v.name||title+' #'+v.id}</strong><div className="text-xs text-muted">{v.site||'—'} · ID {v.id}</div></td><td className="num">{number(v.count)}</td><td>{result.total?(v.count/result.total*100).toFixed(1):'0.0'}%</td></tr>)}{group.other>0&&<tr><td>其他组</td><td className="num">{number(group.other)}</td><td>{(group.other/result.total*100).toFixed(1)}%</td></tr>}</tbody></table>{!group.items.length&&<p className="p-3 text-sm text-muted">没有匹配的错误日志</p>}</div></section>})}</div></>}
  </div>
 </Panel>
}

function Trend({view,selected,onSelect,onDrill,Panel,Btn,compact=false}:any){
 const [mode,setMode]=useState<'bar'|'line'>('bar')
 const legend=groups(view)
 const entries=selected?[{code:selected,count:0,color:legend.find(g=>g.code===selected)?.color||colors[0]}]:legend
 const keys=new Set(entries.map(g=>g.code))
 const step=view.bucket_seconds||60,first=Math.floor(view.start/step)*step
 const n=Math.max(0,Math.ceil((view.end-first)/step))
 const series=new Map(entries.map(g=>[g.code,new Array<number>(n).fill(0)]))
 for(const row of view.buckets as Bucket[]){
  const k=selected?row.code:keys.has(row.code)?row.code:other
  const i=Math.floor((row.stamp-first)/step),a=series.get(k)
  if(a&&i>=0&&i<n)a[i]+=row.count
 }
 const totals=Array.from({length:n},(_,i)=>entries.reduce((sum,g)=>sum+(series.get(g.code)?.[i]||0),0))
 const peak=Math.max(1,...totals),unit=Math.pow(10,Math.floor(Math.log10(peak)))
 const max=peak<=10?10:Math.ceil(peak/unit)*unit
 const W=compact?480:920,H=compact?250:286,L=70,R=20,T=16,B=48,PW=W-L-R,PH=H-T-B,dx=PW/Math.max(1,n)
 const x=(i:number)=>L+(i+.5)*dx,y=(v:number)=>T+PH-v/max*PH
 const tickCount=Math.min(compact?3:6,n)
 const ticks=Array.from({length:tickCount},(_,j)=>Math.round(j*Math.max(0,n-1)/Math.max(1,tickCount-1)))
 const bounds=(i:number)=>({start:Math.max(view.start,first+i*step),end:Math.min(view.end,first+(i+1)*step)})
 const interval=(i:number)=>date(bounds(i).start,true)+' — '+date(bounds(i).end,true)
 const drill=(i:number,code:string)=>{if(code!==other)onDrill(code,bounds(i).start,bounds(i).end)}
 const interact=(i:number,code:string,count:number)=>code===other?{}:{role:'button',tabIndex:0,'aria-label':interval(i)+' '+label(code)+' '+number(count)+' 条，查看来源',className:'cursor-pointer hover:opacity-75',onClick:()=>drill(i,code),onKeyDown:(e:React.KeyboardEvent)=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();drill(i,code)}}}
 const peaks=[...totals.keys()].sort((a,b)=>totals[b]-totals[a]).slice(0,3).filter(i=>totals[i]>0)
 return <Panel title="错误数量趋势" extra={<div className="flex gap-2"><Btn primary={mode==='bar'} onClick={()=>setMode('bar')}>柱状</Btn><Btn primary={mode==='line'} onClick={()=>setMode('line')}>折线</Btn></div>}>
  <div className="min-w-0 space-y-3 p-4">
   <div className="flex flex-wrap items-center gap-2 text-sm"><label className="flex items-center gap-2">状态码<select className={field} value={selected} onChange={e=>onSelect(e.target.value)}><option value="">全部状态码</option>{view.distribution.map((g:CodeCount)=><option key={g.code} value={g.code}>{label(g.code)}</option>)}</select></label><Btn onClick={()=>onDrill(selected,view.start,view.end)}>查看当前范围来源</Btn><span className="text-xs text-muted">每个桶 {step/60} 分钟 · 北京时间 · 点击柱体、数据点或峰值时段下钻</span></div>
   <div className="flex flex-wrap gap-1.5" aria-label="趋势状态码快捷筛选"><Btn primary={!selected} onClick={()=>onSelect('')}>全部</Btn>{view.distribution.map((g:CodeCount)=><Btn key={g.code} primary={selected===g.code} onClick={()=>onSelect(g.code)}>{label(g.code)}</Btn>)}</div>
   <div className="overflow-x-auto"><svg viewBox={'0 0 '+W+' '+H} className={compact?"w-full":"w-full min-w-[620px]"} role="img" aria-label="按时间分桶的错误日志数量趋势图">
    {[0,.25,.5,.75,1].map(t=><g key={t}><line x1={L} x2={W-R} y1={y(t*max)} y2={y(t*max)} stroke="#e2e8f0"/><text x={L-9} y={y(t*max)+4} fontSize={compact?14:11} fill="#64748b" textAnchor="end">{number(Math.round(t*max))}</text></g>)}
    {mode==='bar'?totals.map((_,i)=>{let stack=0;return <g key={i}>{entries.map(g=>{const v=series.get(g.code)?.[i]||0,top=stack+v,yy=y(top),height=y(stack)-yy;stack=top;return v>0?<rect key={g.code} x={x(i)-dx*.36} y={yy} width={Math.max(.7,dx*.72)} height={height} fill={g.color} {...interact(i,g.code,v)}><title>{interval(i)} · {label(g.code)}：{number(v)} 条</title></rect>:null})}</g>}):entries.map(g=>{const a=series.get(g.code)||[];return <g key={g.code}><polyline points={a.map((v,i)=>x(i)+','+y(v)).join(' ')} fill="none" stroke={g.color} strokeWidth="2"/>{a.map((v,i)=>v>0?<circle key={i} cx={x(i)} cy={y(v)} r={n>200?2:4} fill={g.color} {...interact(i,g.code,v)}><title>{interval(i)} · {label(g.code)}：{number(v)} 条</title></circle>:null)}</g>})}
    {ticks.map((i,j)=><text key={j} x={x(i)} y={H-18} textAnchor={j===0?'start':j===ticks.length-1?'end':'middle'} fill="#64748b" fontSize={compact?14:11}>{date(Math.max(view.start,first+i*step),true)}</text>)}
   </svg></div>
   <div className="flex flex-wrap items-center gap-2 text-xs" aria-label="趋势图例">{legend.map(g=>g.code===other?<span key={g.code} className="inline-flex items-center gap-1 px-2 py-1 text-muted"><i className="h-2.5 w-2.5 rounded-sm" style={{background:g.color}}/>{label(g.code)}</span>:<button type="button" key={g.code} aria-pressed={selected===g.code} className={"inline-flex items-center gap-1 rounded-md border border-line px-2 py-1 hover:bg-slate-50 "+(selected===g.code?"border-accent bg-teal-50 font-medium":selected?"opacity-50":"")} onClick={()=>onSelect(selected===g.code?"":g.code)}><i className="h-2.5 w-2.5 rounded-sm" style={{background:g.color}}/>{label(g.code)}</button>)}</div>
   {!!peaks.length&&<div className="rounded-lg bg-slate-50 p-3 text-sm"><strong>峰值时段</strong><div className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-muted">{peaks.map(i=><button type="button" key={i} className="rounded border border-line bg-white px-2 py-1 hover:text-accent" onClick={()=>drill(i,selected)}>{interval(i)} <strong className="text-slate-800">{number(totals[i])} 条</strong> · 查看来源</button>)}</div></div>}
  </div>
 </Panel>
}
function OverviewPanel({api,post,Panel,Btn,active,refreshToken,onAlert,onFingerprints,overviewOnly=false}:any){
 const [status,setStatus]=useState<Obj|null>(null),[start,setStart]=useState(''),[end,setEnd]=useState('')
 const [selected,setSelected]=useState(''),[error,setError]=useState(''),[busy,setBusy]=useState(false)
 const [preset,setPreset]=useState<number|null>(1440),[waitingDefault,setWaitingDefault]=useState(false)
 const [requested,setRequested]=useState<{start:number,end:number}|null>(null)
 const [drillRequest,setDrillRequest]=useState<DrillRequest|null>(null)
 const selectCode=(code:string)=>{setSelected(code);setDrillRequest(null)}
 const initialized=useRef(false),inFlight=useRef(false),live=useRef(active);live.current=active
 const view=status?.view as Overview|undefined
 function range(data:Obj,minutes=1440){const to=Math.floor((data.data_as_of||0)/60)*60;return {from:Math.max(to-minutes*60,Math.ceil((data.coverage_start||0)/60)*60),to}}
 async function submit(from:number,to:number){
  if(!live.current||inFlight.current||from<=0||to<=from)return
  inFlight.current=true;initialized.current=true;setRequested({start:from,end:to});setWaitingDefault(false);setBusy(true);setError('');setSelected('');setDrillRequest(null)
  try{const next=await post(root+'/overview',{start:from,end:to});if(live.current)setStatus(old=>({...old,view:next}))}catch(e){if(live.current)setError(message(e))}
  finally{inFlight.current=false;setBusy(false)}
 }
 useEffect(()=>{
  if(!active)return
  let disposed=false,timer:ReturnType<typeof setTimeout>|undefined
  async function load(){
   try{
    const data=await api(root+'/overview');if(disposed)return
    setStatus(data)
    if(!initialized.current&&data.available&&data.data_as_of>0){
     const v=data.view,def=range(data),from=def.from,to=def.to
     if(from>0&&to>from){
      setStart(asInput(from));setEnd(asInput(to));setRequested({start:from,end:to});setPreset(1440)
      const same=v?.start===from&&v?.end===to
      // The last server job is shared across sessions. It is not this
      // visitor's preferred time range. Never cancel another active job.
      if(v?.state==='running'&&!same){setWaitingDefault(true)}else{
       initialized.current=true;setWaitingDefault(false)
       if(!(same&&(v.state==='running'||v.state==='ready'&&v.snapshot_id===data.snapshot_id)))void submit(from,to)
      }
     }
    }
   }catch(e){if(!disposed)setError(message(e))}
   finally{if(!disposed)timer=setTimeout(load,2500)}
  }
  void load();return()=>{disposed=true;if(timer)clearTimeout(timer)}
 },[active,refreshToken])
 const valid=!!status?.available&&!!start&&!!end&&fromInput(start)>=(status?.coverage_start||0)&&fromInput(end)<=(status?.data_as_of||0)&&fromInput(end)>fromInput(start)&&fromInput(end)-fromInput(start)<=31*86400
 const running=view?.state==='running'
 const choose=(minutes:number)=>{if(!status)return;const {from,to}=range(status,minutes);if(from>0&&to>from){setPreset(minutes);setStart(asInput(from));setEnd(asInput(to));void submit(from,to)}}
 const actual=view?.state==='ready'&&!!requested&&view.start===requested.start&&view.end===requested.end
 const openDrill=(code:string,from:number,to:number)=>{if(!view?.id||!view.snapshot_id)return;setDrillRequest({overview_id:view.id,snapshot_id:view.snapshot_id,code,start:from,end:to})}
 return <div className="min-w-0 space-y-4">
  {error&&<Notice>{error} <button className="ml-2 underline" onClick={()=>setError('')}>关闭</button></Notice>}
  <Panel title="统计时间范围">
   <div className="space-y-3 p-4">
    <div className="flex flex-wrap gap-2">{[[60,'最近1小时'],[360,'最近6小时'],[1440,'最近24小时'],[10080,'最近7天'],[43200,'最近30天']].map(([m,t])=><Btn key={m} primary={preset===m} disabled={busy||running||!status?.available} onClick={()=>choose(Number(m))}>{t}</Btn>)}</div>
    <div className="flex flex-wrap items-end gap-3"><label className="grid gap-1 text-xs text-muted">开始时间<input className={field} type="datetime-local" value={start} onChange={e=>{setPreset(null);setStart(e.target.value)}}/></label><label className="grid gap-1 text-xs text-muted">结束时间（不含）<input className={field} type="datetime-local" value={end} onChange={e=>{setPreset(null);setEnd(e.target.value)}}/></label><Btn primary disabled={!valid||busy||running} onClick={()=>submit(fromInput(start),fromInput(end))}>查询概览</Btn>{running&&!overviewOnly&&<Btn onClick={async()=>{try{await post(root+'/overview/cancel',{id:view.id})}catch(e){setError(message(e))}}}>取消统计</Btn>}</div>
    <p className="text-xs text-muted">可用范围：{date(status?.coverage_start)} — {date(status?.data_as_of)}。按本地已同步快照统计，不扫描生产 PG。</p>
    {status&&!status.available&&<p className="text-sm text-muted">当前分析站未提供错误归因统计。</p>}
    {waitingDefault&&<p role="status" className="text-xs text-muted">已有统计任务正在运行，结束后将自动查询最新同步水位之前的最近24小时。</p>}
    {running&&<div className="space-y-1"><span className="text-xs text-muted">本地统计分片 {number(view.slices_done)} / {number(view.slices_total)}</span><progress aria-label="错误概览统计进度" className="h-3 w-full accent-teal-600" value={view.slices_done||0} max={view.slices_total||1}/></div>}
    {view?.state==='failed'&&<Notice>{errors[view.error||'']||'统计失败，请缩小范围后重试'}</Notice>}
   </div>
  </Panel>
  {actual&&<>
   <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">{[['错误日志总数',view.total],['状态码种类',view.distribution.length],['未知状态码',view.unknown],['缺少指纹',view.missing_fingerprint]].map(([k,v])=><div key={String(k)} className="rounded-xl border border-line bg-white p-4"><div className="text-xs text-muted">{k}</div><strong className="mt-2 block text-xl tabular-nums">{number(v)}</strong></div>)}</div>
   <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted"><span>统计范围：{date(view.start)} — {date(view.end)}；口径为 type=5 错误日志条数，不是去重失败请求数。</span>{onFingerprints&&<Btn onClick={()=>onFingerprints(view.start,view.end)}>查看错误指纹</Btn>}</div>
   <Distribution view={view} selected={selected} onSelect={selectCode} onAlert={onAlert} Panel={Panel} Btn={Btn}/>
   <Trend compact={overviewOnly} view={view} selected={selected} onSelect={selectCode} onDrill={openDrill} Panel={Panel} Btn={Btn}/>
   {drillRequest&&drillRequest.overview_id===view.id&&<ErrorDrilldown key={JSON.stringify(drillRequest)} request={drillRequest} api={api} post={post} Panel={Panel} Btn={Btn} active={active} onClose={()=>setDrillRequest(null)}/>}
  </>}
 </div>
}
const health:Obj={waiting:'等待首次评估',disabled:'暂无启用规则',healthy:'评估正常',evaluating:'正在评估',stale:'数据同步延迟，暂不告警',coverage:'部分窗口未覆盖',source_blocked:'数据源待确认',query_unavailable:'本地查询暂不可用',queue_full:'通知队列已满'}
const eventState:Obj={pending:'待投递',sending:'投递中',sent:'已发送',failed:'失败',unknown:'投递结果不确定',expired:'过期',canceled:'已取消'}
function AlertPanel({api,post,Panel,Btn,active,refreshToken,target}:any){
 const [status,setStatus]=useState<Obj|null>(null),[draft,setDraft]=useState<Obj|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(false)
 const edit=(v:Obj)=>setDraft({action:'save',id:v.id||'',target_kind:v.target_kind,target:v.target,mode:v.mode,window_minutes:v.window_minutes,threshold:v.threshold,cooldown_minutes:v.cooldown_minutes,notify_recovery:!!v.notify_recovery,enabled:!!v.enabled})
 const fresh=(t?:Target)=>edit({target_kind:t?.kind||'status',target:t?.value||'503',mode:'increase',window_minutes:10,threshold:100,cooldown_minutes:30,notify_recovery:true,enabled:false})
 useEffect(()=>{if(target)fresh(target)},[target])
 useEffect(()=>{if(!active)return;let disposed=false,timer:ReturnType<typeof setTimeout>|undefined;async function load(){try{const v=await api(root+'/alerts');if(!disposed)setStatus(v)}catch(e){if(!disposed)setError(message(e))}finally{if(!disposed)timer=setTimeout(load,5000)}}void load();return()=>{disposed=true;if(timer)clearTimeout(timer)}},[active,refreshToken])
 async function act(v:Obj){if(!active||busy)return;setBusy(true);setError('');try{await post(root+'/alerts/rules',v);setStatus(await api(root+'/alerts'));setDraft(null)}catch(e){setError(message(e))}finally{setBusy(false)}}
 const change=(k:string,v:any)=>setDraft(old=>old?{...old,[k]:v}:null)
 const rules:Obj[]=status?.rules||[],events:Obj[]=status?.events||[]
 return <div className="min-w-0 space-y-4">
  {error&&<Notice>{error}</Notice>}
  <Panel title="告警规则" extra={<Btn primary disabled={!status?.available||status?.broken||busy} onClick={()=>fresh()}>新建规则</Btn>}>
   <div className="space-y-4 p-4">
    <div className="rounded-lg bg-slate-50 p-3 text-sm"><strong>{health[status?.health]||status?.health||'读取状态…'}</strong><p className="mt-1 text-xs text-muted">评估水位：{date(status?.watermark)}；上次钉钉投递轮询：{date(status?.last_delivery_poll)}。超过 5 分钟同步延迟时暂停评估。消息通过运管站既有报错通知通道投递。</p></div>
    {status&&!status.available&&<p className="text-sm text-muted">当前分析站未提供告警服务。</p>}
    {status?.broken&&<Notice>告警配置存储异常，已停止告警。</Notice>}
    {rules.map(r=><div key={r.id} className="space-y-2 rounded-lg border border-line p-3 text-sm"><div className="flex flex-wrap justify-between gap-2"><strong className="min-w-0 break-all">{r.target_kind==='status'?label(r.target):r.target}</strong><span>{r.enabled?(r.active?'告警条件命中':'已启用'):'已停用'}</span></div><div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted"><span>{r.window_minutes} 分钟 · {r.mode==='increase'?'环比增量':'总次数'} ≥ {number(r.threshold)} 条</span><span>冷却 {r.cooldown_minutes} 分钟</span><span>当前 {number(r.last_count)} / 上一窗口 {number(r.previous_count)}</span><span>上次评估 {date(r.last_end)}</span></div><div className="flex flex-wrap gap-2"><Btn disabled={busy||status.broken} onClick={()=>edit(r)}>编辑规则</Btn><Btn disabled={busy||status.broken} onClick={()=>act({action:'save',id:r.id,target_kind:r.target_kind,target:r.target,mode:r.mode,window_minutes:r.window_minutes,threshold:r.threshold,cooldown_minutes:r.cooldown_minutes,notify_recovery:r.notify_recovery,enabled:!r.enabled})}>{r.enabled?'停用':'启用'}</Btn><Btn danger disabled={busy||status.broken} onClick={()=>{if(window.confirm('删除这条告警规则？'))void act({action:'delete',id:r.id})}}>删除规则</Btn></div></div>)}
    {!rules.length&&<p className="text-sm text-muted">暂无规则。可以在概览或指纹分析中选择目标创建。</p>}
    {draft&&<div className="space-y-3 rounded-lg border border-line bg-slate-50 p-4" data-testid="error-alert-editor">
     <strong>{draft.id?'编辑告警规则':'新建告警规则'}</strong>
     <div className="grid gap-3 sm:grid-cols-2"><label className="grid gap-1 text-sm">目标类型<select className={field} value={draft.target_kind} onChange={e=>{change('target_kind',e.target.value);change('target',e.target.value==='status'?'503':'')}}><option value="status">HTTP 状态码</option><option value="fingerprint">精确错误指纹</option></select></label><label className="grid min-w-0 gap-1 text-sm">监控目标<input className={field} value={draft.target} onChange={e=>change('target',e.target.value)} placeholder={draft.target_kind==='status'?'503 或 unknown':'完整归一化指纹'}/></label>
      <label className="grid gap-1 text-sm">判断方式<select className={field} value={draft.mode} onChange={e=>change('mode',e.target.value)}><option value="count">窗口总次数</option><option value="increase">相比上一等长窗口增加</option></select></label><label className="grid gap-1 text-sm">窗口（分钟，1–60）<input className={field} type="number" min={1} max={60} value={draft.window_minutes} onChange={e=>change('window_minutes',Number(e.target.value))}/></label><label className="grid gap-1 text-sm">阈值（条）<input className={field} type="number" min={1} value={draft.threshold} onChange={e=>change('threshold',Number(e.target.value))}/></label><label className="grid gap-1 text-sm">通知冷却（分钟）<input className={field} type="number" min={1} max={1440} value={draft.cooldown_minutes} onChange={e=>change('cooldown_minutes',Number(e.target.value))}/></label></div>
     <div className="flex flex-wrap gap-4 text-sm"><label className="flex items-center gap-2"><input type="checkbox" checked={draft.enabled} onChange={e=>change('enabled',e.target.checked)}/>启用告警</label><label className="flex items-center gap-2"><input type="checkbox" checked={draft.notify_recovery} onChange={e=>change('notify_recovery',e.target.checked)}/>恢复时通知</label></div>
     <p className="text-xs text-muted">按同步水位评估最近完整窗口；该规则只发送通知，不授权任何自动删除。</p>
     <div className="flex gap-2"><Btn primary disabled={busy||!draft.target||!Number.isInteger(draft.window_minutes)||draft.window_minutes<1||draft.window_minutes>60||!Number.isInteger(draft.threshold)||draft.threshold<1||!Number.isInteger(draft.cooldown_minutes)||draft.cooldown_minutes<1||draft.cooldown_minutes>1440||!status?.available||status?.broken} onClick={()=>act(draft)}>保存告警规则</Btn><Btn disabled={busy} onClick={()=>setDraft(null)}>取消</Btn></div>
    </div>}
   </div>
  </Panel>
  <Panel title="告警历史"><div className="space-y-2 p-4">{events.map(v=><div key={v.id} className="space-y-1 rounded-lg border border-line p-3 text-sm"><div className="flex flex-wrap items-center justify-between gap-2"><strong className="min-w-0 break-all">{v.kind==='recovery'?'恢复':'触发'} · {v.target_kind==='status'?label(v.target):v.target}</strong><span>{eventState[v.state]||v.state}</span></div><div className="flex flex-wrap gap-3 text-xs text-muted"><span>{date(v.window_end)}（窗口结束）</span><span>当前 {number(v.count)} 条</span><span>上一窗口 {number(v.previous_count)} 条</span><span>增量 {number(v.count-v.previous_count)} 条</span></div></div>)}{!events.length&&<p className="text-sm text-muted">暂无告警事件。</p>}</div></Panel>
 </div>
}
export default function ErrorAttributionCenter(props:any){
 const [tab,setTab]=useState<Tab>('overview'),[target,setTarget]=useState<Target|undefined>(undefined),[window,setWindow]=useState<{start:number,end:number}|undefined>(undefined)
 const active=props.active!==false
 const onAlert=(v:Target)=>{setTarget({...v});setTab('alerts')}
 const onFingerprints=(start:number,end:number)=>{setWindow({start,end});setTab('fingerprints')}
 if(props.overviewOnly)return <div className="error-overview-only min-w-0"><OverviewPanel {...props} active={active}/></div>
 return <div className="min-w-0 space-y-4">
  <div className="rounded-xl border border-line bg-white p-2" role="tablist" aria-label="错误归因">{tabs.map(t=><button key={t.id} role="tab" aria-selected={t.id===tab} className={'rounded-md px-3 py-2.5 text-sm font-medium '+(tab===t.id?'bg-accent text-white':'text-muted hover:bg-slate-50')} onClick={()=>setTab(t.id)}>{t.label}</button>)}</div>
  <div hidden={tab!=='overview'} role="tabpanel"><OverviewPanel {...props} active={active&&tab==='overview'} onAlert={onAlert} onFingerprints={onFingerprints}/></div>
  <div hidden={tab!=='fingerprints'&&tab!=='cleanup'} role="tabpanel"><ErrorGovernancePanel {...props} active={active&&(tab==='fingerprints'||tab==='cleanup')} section={tab==='cleanup'?'cleanup':'fingerprints'} selectedWindow={window} onCleanup={()=>setTab('cleanup')} onAlert={onAlert}/></div>
  <div hidden={tab!=='alerts'} role="tabpanel"><AlertPanel {...props} active={active&&tab==='alerts'} target={target}/></div>
 </div>
}
