import React,{useEffect,useRef,useState} from 'react'

const root='/admin/error-governance'
type Obj=Record<string,any>
const pretty=(v:any)=>typeof v==='number'?v.toLocaleString('zh-CN',{maximumFractionDigits:1}):'—'
const shanghai=(v:number)=>v>0?new Date(v*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const asInput=(v:number)=>new Date((v+8*3600)*1000).toISOString().slice(0,16)
const fromInput=(v:string)=>Math.floor(Date.parse(v+'+08:00')/1000)
const states:Obj={idle:'未开始',running:'执行中',previewing:'扫描 PG 中',ready:'等待确认',paused:'手动暂停',pressure_paused:'负载保护暂停',partial:'部分完成',success:'已完成',canceled:'已取消',failed:'失败',interrupted:'中断，需重新预检'}
const reasons:Obj={
 manual:'管理员暂停',health_check:'重新检查 PG 健康状态',health_unknown:'无法确认 PG 健康状态',pg_busy_or_replication_lag:'PG 活跃连接、锁等待或复制延迟异常',pg_probe_slow:'PG 探测响应较慢',
 ERROR_CLEANUP_RESTART_REPREVIEW:'服务重启，旧清单不可继续；最后一批可能已提交，请重新预检',
 ERROR_CLEANUP_COMMIT_UNCERTAIN:'最后一批事务提交结果未知，请重新预检，不要直接重试',
 ERROR_CLEANUP_AUDIT_FAILED:'审计记录写入失败，已停止，请检查配置卷',
 ERROR_CLEANUP_PLAN_LIMIT:'本次匹配超过 500 万条，请缩短时间范围',
 ERROR_CLEANUP_SCHEMA_OR_PRIVILEGE:'PG 权限不足、缺少必要索引或存在不支持的表结构；未执行删除',
 ERROR_CLEANUP_SOURCE_CHANGED:'数据源身份发生变化，已拒绝操作',
 ERROR_CLEANUP_REPREVIEW:'预检已过期或清单发生变化，请取消后重新预检',
 ERROR_CLEANUP_BATCH_FAILED:'当前批次失败，已停止，请检查 PG 负载后重新预检',
 ERROR_CLEANUP_SCAN_FAILED:'PG 扫描失败，未执行删除；请缩短时间范围或检查源库负载',
 ERROR_CLEANUP_CONNECT_FAILED:'无法连接 PG 或连接中断',
 ERROR_CLEANUP_SOURCE_BUSY:'同一 PG 已有错误治理任务',
 ERROR_CLEANUP_CANCELED:'管理员取消；已提交的批次不会回滚',
 ERROR_CLEANUP_CANCEL_REQUESTED:'正在取消',
 ERROR_CLUSTER_TOO_MANY_GROUPS:'错误指纹超过 3000 种，请缩短统计范围',
 ERROR_CLUSTER_QUERY_FAILED:'归档查询失败或超出预算，请缩短时间范围',
 ERROR_CLUSTER_NOT_COVERED:'所选时间范围超出已同步的快照',
 ERROR_CLUSTER_TEXT_DISABLED:'日志正文归档未开启，不能按历史正文聚类',
 ERROR_CLEANUP_BUSY:'已有任务或待确认清单，请先处理',
 ERROR_CLEANUP_INVALID_TARGET:'无效的错误指纹或时间范围',
 ERROR_GOVERNANCE_INVALID_WINDOW:'请设置有效的时间范围（最多 31 天）',
 ERROR_CLEANUP_CONFIRM_REQUIRED:'请输入确认词并检查清理参数'
}
const message=(e:any)=>reasons[e?.code]||reasons[e?.message]||e?.message||'请求失败'
const active=(state:string)=>['previewing','running','paused','pressure_paused'].includes(state)
const fieldClass='rounded-lg border border-line bg-white px-3 py-2 text-sm'
function Progress({value,total,label}:{value:number,total:number,label:string}){
 const percent=total>0?Math.min(100,Math.max(0,value/total*100)):0
 return <div className="space-y-1.5"><div className="flex justify-between gap-2 text-sm"><span>{label}</span><strong className="num">{percent.toFixed(1)}%</strong></div>
 <progress aria-label={label} className="h-3 w-full accent-teal-600" max={100} value={percent}/></div>
}
export default function ErrorGovernancePanel({api,post,Panel,Btn}:any){
 const [view,setView]=useState<Obj|null>(null)
 const [error,setError]=useState('')
 const [busy,setBusy]=useState(false)
 const [start,setStart]=useState('')
 const [end,setEnd]=useState('')
 const [batch,setBatch]=useState(1000)
 const [delay,setDelay]=useState(1000)
 const [confirm,setConfirm]=useState('')
 const initialized=useRef(false)
 const lastTask=useRef('')
 const loading=useRef(false)
 async function refresh(){
  if(loading.current)return
  loading.current=true
  try{
   const data=await api(root)
   setView(data)
   if(!initialized.current&&data.data_as_of>0){
    initialized.current=true
    const to=Math.floor(data.data_as_of/60)*60
    const from=Math.max(to-86400,Math.ceil((data.coverage_start||1)/60)*60)
    setStart(asInput(Math.min(from,to)));setEnd(asInput(to))
   }
   const rec=data.records?.[0]
   if(rec&&lastTask.current!==rec.id){lastTask.current=rec.id;setConfirm('');setBatch(rec.batch_size||1000);setDelay(rec.interval_ms||1000)}
  }catch(e){setError(message(e))}
  finally{loading.current=false}
 }
 useEffect(()=>{void refresh();const t=window.setInterval(()=>{if(!document.hidden)void refresh()},2000);return()=>window.clearInterval(t)},[])
 async function act(path:string,body:Obj){
  if(busy)return
  setBusy(true);setError('')
  try{await post(root+path,body);await refresh()}catch(e){setError(message(e))}finally{setBusy(false)}
 }
 const cluster=view?.cluster
 const rec=view?.records?.[0]
 const processing=rec&&active(rec.state)
 const ready=rec?.state==='ready'
 const locked=processing||ready
 const validPace=Number.isInteger(batch)&&batch>=100&&batch<=1000&&Number.isInteger(delay)&&delay>=1000&&delay<=60000
 const action=(a:string)=>void act('/control',{id:rec.id,action:a,batch_size:batch,interval_ms:delay})
 const windowValid=!!start&&!!end&&fromInput(end)>fromInput(start)&&fromInput(end)-fromInput(start)<=31*86400
 return <div className="space-y-4">
  <div className="rounded-lg border border-line bg-white p-4 text-sm leading-6 text-muted">
   历史统计基于分析站不可变归档；PG 清理仅针对人工确认的 type=5 错误记录，不删除消费日志，也不删除 DuckDB / Parquet 历史。PG 预检与清理独立分批、单连接、限速执行。
  </div>
  {error&&<div role="alert" className="rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-800">{error}<button className="ml-3 underline" onClick={()=>setError('')}>关闭</button></div>}
  {!view&&<Panel title="错误日志治理"><p className="p-5 text-sm text-muted">读取状态…</p></Panel>}
  {view&&!view.available&&<Panel title="错误日志治理"><p className="p-5 text-sm text-muted">仅支持具备持久化运行配置的镜像模式。</p></Panel>}
  {view?.available&&<>
   {!view.write_enabled&&<div className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-800">当前只允许预检。实际删除须部署时设置 ANALYTICS_PG_MAINTENANCE_ENABLED=1 并重启，且数据源账号需具备 logs 的 DELETE 权限及 PG 健康统计可见性。</div>}
   {view.audit_failed&&<div role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-800">审计写入失败，已禁止继续操作。</div>}
   <Panel title="历史错误聚类" extra={<Btn disabled={busy} onClick={()=>void refresh()}>刷新状态</Btn>}>
    <div className="space-y-4 p-4">
     {!view.text_enabled&&<p className="text-sm text-amber-800">正文归档未开启，无法聚类；请检查运行配置。已归档的无正文记录不会自动补齐。</p>}
     <div className="flex flex-wrap items-end gap-3">
      <label className="grid gap-1 text-xs text-muted">开始时间（北京时间）<input type="datetime-local" className={fieldClass} value={start} onChange={e=>setStart(e.target.value)}/></label>
      <label className="grid gap-1 text-xs text-muted">结束时间（不含）<input type="datetime-local" className={fieldClass} value={end} onChange={e=>setEnd(e.target.value)}/></label>
      <Btn primary disabled={busy||!view.text_enabled||!windowValid||cluster?.state==='running'} onClick={()=>void act('/clusters',{start:fromInput(start),end:fromInput(end)})}>统计错误</Btn>
     </div>
     {cluster?.state==='running'&&<Progress value={cluster.days_done||0} total={cluster.days_total||1} label="归档聚类进度（按日期分片）"/>}
     {cluster?.state==='failed'&&<p role="alert" className="text-sm text-rose-700">{reasons[cluster.error]||cluster.error}</p>}
     {cluster?.state==='ready'&&<>
      <div className="flex flex-wrap gap-5 text-sm"><span>总错误 <strong className="num">{pretty(cluster.total)}</strong></span><span>错误指纹 <strong className="num">{pretty(cluster.groups)}</strong></span><span>缺少正文 <strong className="num">{pretty(cluster.missing)}</strong></span></div>
      <p className="text-xs text-muted">{shanghai(cluster.start)} — {shanghai(cluster.end)}（截至所选快照）；最多展示 100 个最高频指纹，次数不因 PG 清理改变。</p>
      <div className="overflow-x-auto"><table><thead><tr><th>错误指纹（动态 ID 已归一化）</th><th>状态码</th><th>历史次数</th><th>首次 / 最近出现</th><th>操作</th></tr></thead><tbody>
      {(cluster.items||[]).map((item:Obj)=><tr key={item.fingerprint}><td className="min-w-[220px] max-w-[640px] whitespace-pre-wrap break-all text-sm">{item.fingerprint}</td><td>{item.status||'—'}</td><td className="num">{pretty(item.count)}</td><td className="whitespace-nowrap text-xs">{shanghai(item.first)}<br/>{shanghai(item.last)}</td><td><Btn disabled={busy||!!locked||view.audit_failed||!item.cleanable} onClick={()=>void act('/preview',{fingerprint:item.fingerprint,start:cluster.start,end:cluster.end})}>PG 清理预检</Btn>{!item.cleanable&&<p className="text-xs text-muted">正文脱敏、截断或过长，不可清理</p>}</td></tr>)}
      </tbody></table>{!cluster.items?.length&&<p className="p-4 text-sm text-muted">该时间段没有可展示的错误正文。</p>}</div>
     </>}
    </div>
   </Panel>
   <Panel title="PG 清理任务">
    <div className="space-y-4 p-4">
     {!rec&&<p className="text-sm text-muted">请先从错误聚类选择需要清理的类型，扫描 PG 生成确认清单。预检不会删除任何日志。</p>}
     {rec&&<>
      <div className="flex flex-wrap items-center justify-between gap-2"><strong>{states[rec.state]||rec.state}</strong><span className="text-xs text-muted">任务 ID：{rec.id}</span></div>
      <p className="break-all rounded-lg bg-slate-50 p-3 text-sm">{rec.fingerprint}</p>
      <p className="text-xs text-muted">目标 PG：{rec.database||'待检查'} · {shanghai(rec.start)} — {shanghai(rec.end)}（结束时间不含）</p>
      {rec.phase==='scan'&&<><Progress value={Math.max(0,rec.scan_stamp-rec.start)} total={rec.end-rec.start} label="PG 预检时间范围扫描进度"/><p className="text-sm">已扫描 {pretty(rec.scanned)} 条；已匹配 {pretty(rec.count)} 条。预检完成前数量尚未确定。</p></>}
      {ready&&<div className="space-y-3 rounded-lg border border-amber-200 bg-amber-50 p-4">
       <strong>PG 预检完成：{pretty(rec.count)} 条</strong>
       <p className="text-sm">清单只包含本次预检匹配的记录 ID。删除时再次复核；新写入日志不会自动加入任务。清单有效期为 30 分钟。</p>
       {rec.count>0&&<label className="grid gap-1 text-sm">确认删除不可撤销，请输入 DELETE ERROR LOGS<input className={fieldClass} value={confirm} onChange={e=>setConfirm(e.target.value)} autoComplete="off"/></label>}
      </div>}
      {(rec.started_at>0||rec.phase==='delete'||rec.phase==='done')&&<>
       <Progress value={rec.processed||0} total={rec.count||1} label="清单处理进度（已提交批次）"/>
       <Progress value={rec.deleted||0} total={rec.count||1} label="实际删除进度"/>
       <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        {[[ '待处理',Math.max(0,rec.count-rec.processed)],['已删除',rec.deleted],['跳过 / 已不存在',rec.skipped],['完成批次',rec.batches]].map(([label,v])=><div key={String(label)} className="rounded-lg border border-line p-3"><div className="text-xs text-muted">{label}</div><div className="num mt-1 text-lg font-semibold">{pretty(v)}</div></div>)}
       </div>
       <div className="flex flex-wrap gap-4 text-sm text-muted"><span>最近批次平均速度：{pretty(rec.rate)} 条/秒</span><span>最近批次 SQL：{pretty(rec.last_ms)} ms</span>{rec.state==='running'&&rec.rate>0&&<span>预计剩余约 {Math.ceil((rec.count-rec.processed)/rec.rate/60)} 分钟（不含负载暂停）</span>}</div>
       {rec.in_flight&&<p className="text-xs text-muted">当前批次执行中，进度仅在事务提交并写入审计后更新。</p>}
      </>}
      {rec.reason&&<p role="status" className="rounded-lg bg-slate-50 p-3 text-sm">{reasons[rec.reason]||rec.reason}</p>}
      {(processing||ready)&&<>
       <div className="flex flex-wrap items-end gap-3">
        <label className="grid gap-1 text-xs text-muted">每批最多处理行数（100–1000）<input className={fieldClass} type="number" min={100} max={1000} step={100} value={batch} onChange={e=>setBatch(Number(e.target.value))}/></label>
        <label className="grid gap-1 text-xs text-muted">批次间隔（ms，1000–60000）<input className={fieldClass} type="number" min={1000} max={60000} step={1000} value={delay} onChange={e=>setDelay(Number(e.target.value))}/></label>
        {processing&&<Btn disabled={busy||!validPace||view.audit_failed} onClick={()=>action('pace')}>应用限速</Btn>}
       </div>
       <div className="flex flex-wrap gap-2">
        {ready&&<Btn danger disabled={busy||!view.write_enabled||!validPace||rec.count<=0||confirm!=='DELETE ERROR LOGS'||view.audit_failed} onClick={()=>void act('/start',{id:rec.id,count:rec.count,confirm,batch_size:batch,interval_ms:delay})}>确认开始删除</Btn>}
        {processing&&rec.phase==='delete'&&rec.state!=='paused'&&<Btn disabled={busy} onClick={()=>action('pause')}>暂停（本批结束后）</Btn>}
        {rec.state==='paused'&&<Btn primary disabled={busy} onClick={()=>action('resume')}>继续（先检查 PG）</Btn>}
        <Btn disabled={busy} onClick={()=>action('cancel')}>{ready?'放弃预检':'取消任务'}</Btn>
       </div>
      </>}
      <p className="text-xs leading-5 text-muted">负载保护使用 PG 活跃连接、表锁、复制状态及探测延迟；这不是直接的 CPU/I/O 测量。状态未知时暂停，连续两次健康后继续。跳过的行不会被自动重扫；重新预检可检查剩余记录。服务重启后需重新预检。</p>
     </>}
    </div>
   </Panel>
   <Panel title="清理审计"><div className="overflow-x-auto"><table><thead><tr><th>开始</th><th>错误类型</th><th>预检匹配</th><th>已删除</th><th>跳过</th><th>状态</th></tr></thead><tbody>{(view.records||[]).map((x:Obj)=><tr key={x.id}><td className="whitespace-nowrap">{shanghai(x.created_at)}</td><td className="max-w-[500px] break-all">{x.fingerprint}</td><td className="num">{pretty(x.count)}</td><td className="num">{pretty(x.deleted)}</td><td className="num">{pretty(x.skipped)}</td><td>{states[x.state]||x.state}</td></tr>)}</tbody></table>{!view.records?.length&&<p className="p-4 text-sm text-muted">暂无记录</p>}</div></Panel>
  </>}
 </div>
}
