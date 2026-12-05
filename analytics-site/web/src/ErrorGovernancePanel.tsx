import React,{useEffect,useRef,useState} from 'react'
import './error-governance.css'

const root='/admin/error-governance'
type Obj=Record<string,any>
const pretty=(v:any)=>typeof v==='number'?v.toLocaleString('zh-CN',{maximumFractionDigits:1}):'—'
const shanghai=(v:number)=>v>0?new Date(v*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const asInput=(v:number)=>new Date((v+8*3600)*1000).toISOString().slice(0,16)
const fromInput=(v:string)=>Math.floor(Date.parse(v+'+08:00')/1000)
const states:Obj={waiting:'等待下一次执行',blocked:'已阻止',stale:'统计已过期，需重新统计',idle:'未开始',running:'执行中',previewing:'扫描 PG 中',ready:'等待确认',no_match:'预检结束 · 无匹配待清理记录',paused:'手动暂停',pressure_paused:'负载保护暂停',partial:'部分完成',success:'已完成',canceled:'已取消',failed:'失败',interrupted:'中断，需重新预检'}
const reasons:Obj={
 manual:'管理员暂停',health_check:'重新检查 PG 健康状态',health_unknown:'无法确认 PG 健康状态',pg_busy_or_replication_lag:'PG 活跃连接、锁等待或复制延迟异常',pg_probe_slow:'PG 探测响应较慢',
 ERROR_CLEANUP_RESTART_REPREVIEW:'服务重启，旧清单不可继续；最后一批可能已提交，请重新预检',
 ERROR_CLEANUP_COMMIT_UNCERTAIN:'最后一批事务提交结果未知，请重新预检，不要直接重试',
 ERROR_CLEANUP_AUDIT_FAILED:'审计记录写入失败，已停止，请检查配置卷',
 ERROR_CLEANUP_RECEIPT_UNAVAILABLE:'本地回执缓存不可用，后续可能需要重新核验',
 ERROR_CLEANUP_RECEIPT_RESET_FAILED:'无法重置本地清理回执，请检查分析站存储',
 ERROR_CLEANUP_PLAN_LIMIT:'本次匹配超过 500 万条，请缩短时间范围',
 ERROR_CLEANUP_SCHEMA_OR_PRIVILEGE:'旧版 PG 安全检查失败；请重新统计',
 ERROR_CLEANUP_READ_SCHEMA:'PG 只读核验不可用：现有 logs 表、读取权限或数据源状态不符合要求。无需新增表',
 ERROR_CLEANUP_POINT_INDEX_MISSING:'现有 logs 表没有可安全按 ID 或时间+ID 定位的索引，已停止 PG 操作；本地聚类不受影响',
 ERROR_CLEANUP_UNIQUE_KEY_REQUIRED:'现有 PG 日志键无法保证唯一，已拒绝删除；本地聚类不受影响',
 ERROR_CLEANUP_WRITE_UNSAFE:'PG 删除权限、主库状态或 DELETE 触发器/外键等安全检查未通过；未执行本批删除',
 ERROR_CLUSTER_NOT_COVERED:'时间范围超出本地快照覆盖，请选择已同步范围',
 ERROR_CLUSTER_BACKFILL_FAILED:'历史指纹补采失败，已保存成功补采的批次，可重试；未删除任何日志',
 ERROR_CATALOG_DISK_LIMIT:'本地错误索引磁盘预算不足，请缩短范围或清理空间',
 ERROR_CATALOG_ROW_LIMIT:'单次本地统计超过 1000 万条错误日志，请缩短范围',
 ERROR_CATALOG_OPEN_FAILED:'分析站本地 DuckDB 错误索引打开失败',
 ERROR_CATALOG_UNSAFE_FILE:'本地错误索引文件权限或类型不安全',
 ERROR_LOCAL_CLUSTER_FAILED:'本地 DuckDB 分片统计或索引操作失败，请缩短时间范围后重试',
 ERROR_CLEANUP_SOURCE_CHANGED:'数据源身份发生变化，已拒绝操作',
 ERROR_CLEANUP_REPREVIEW:'预检已过期或清单发生变化，请取消后重新预检',
 ERROR_CLEANUP_BATCH_FAILED:'当前批次失败，已停止，请检查 PG 负载后重新预检',
 ERROR_CLEANUP_SCAN_FAILED:'PG 扫描失败，未执行删除；请缩短时间范围或检查源库负载',
 ERROR_CLEANUP_CONNECT_FAILED:'无法连接 PG 或连接中断',
 ERROR_CLEANUP_SOURCE_BUSY:'同一 PG 已有错误治理任务',
 ERROR_CLEANUP_CANCELED:'管理员取消；已提交的批次不会回滚',
 ERROR_CLEANUP_CANCEL_REQUESTED:'正在取消',
 ERROR_CLUSTER_TOO_MANY_GROUPS:'错误指纹超过 3000 种，请缩短统计范围',
 ERROR_CLUSTER_QUERY_FAILED:'统计任务初始化失败，请稍后重试',
 ERROR_CLUSTER_TIMEOUT:'扫描达到任务时限，请缩短时间范围后重试',
 ERROR_CLUSTER_RESCAN_REQUIRED:'本地统计结果已过期，请重新统计',
 ERROR_CLUSTER_JOB_CHANGED:'统计任务已变化，请刷新',
 ERROR_CLUSTER_CANCEL_REQUESTED:'正在取消统计',
 ERROR_CLEANUP_BUSY:'已有任务或待确认清单，请先处理',
 ERROR_CLEANUP_INVALID_TARGET:'无效的错误指纹或时间范围',
 ERROR_GOVERNANCE_INVALID_WINDOW:'请设置有效的时间范围（最多 31 天）',
 ERROR_CLEANUP_CONFIRM_REQUIRED:'请输入确认词并检查清理参数',
 ERROR_AUTO_RULE_INVALID:'规则参数无效或错误指纹已过期，请重新统计后配置',
 ERROR_AUTO_RULE_EXISTS:'此错误指纹已有规则，请编辑现有规则',
 ERROR_AUTO_RULE_NOT_FOUND:'规则不存在，请刷新',
 ERROR_AUTO_CONFIRM_REQUIRED:'启用自动删除必须输入确认词',
 ERROR_AUTO_RULE_STORAGE:'本地规则文件读取或写入失败，自动清理已停止',
 ERROR_AUTO_RESTART_REVIEW:'上次自动任务中断，需人工检查后重新启用',
 ERROR_AUTO_COVERAGE_CHANGED:'本地同步覆盖范围发生变化，规则已停用',
 ERROR_AUTO_SYNC_WAIT:'等待新的本地同步数据',
 ERROR_AUTO_CANDIDATE_LIMIT:'候选数量超出安全上限，请先手动处理积压或缩短历史范围',
 ERROR_AUTO_HISTORY_CACHE_REQUIRED:'历史指纹缓存不可用，请重新补采历史指纹',
 ERROR_AUTO_PARTIAL_RETRY:'存在跳过记录，下次重新核验当前范围',
 ERROR_AUTO_RUN_TIMEOUT:'单次任务达到 30 分钟上限',
 ERROR_AUTO_RULE_DISABLED:'规则已停用，停止后续批次'
}
const message=(e:any)=>reasons[e?.code]||reasons[e?.message]||e?.message||'请求失败'
const isActiveState=(state:string)=>['previewing','running','paused','pressure_paused'].includes(state)
const fieldClass='rounded-lg border border-line bg-white px-3 py-2 text-sm'
function Progress({value,total,label}:{value:number,total:number,label:string}){
 const percent=total>0?Math.min(100,Math.max(0,value/total*100)):0
 return <div className="space-y-1.5"><div className="flex justify-between gap-2 text-sm"><span>{label}</span><strong className="num">{percent.toFixed(1)}%</strong></div>
 <progress aria-label={label} className="h-3 w-full accent-teal-600" max={100} value={percent}/></div>
}
export default function ErrorGovernancePanel({api,post,Panel,Btn,active=true,refreshToken=0,section='fingerprints',selectedWindow,onCleanup,onAlert}:any){
 const fingerprintSection=section==='fingerprints'
 const cleanupSection=section==='cleanup'
 const [view,setView]=useState<Obj|null>(null)
 const [audit,setAudit]=useState<Obj|null>(null),[auditOffset,setAuditOffset]=useState(0),[auditError,setAuditError]=useState('')
 const [error,setError]=useState('')
 const [busy,setBusy]=useState(false)
 const [start,setStart]=useState('')
 const [end,setEnd]=useState('')
 const [backfill,setBackfill]=useState(false)
 const [forceRecheck,setForceRecheck]=useState(false)
 const [clusterBatch,setClusterBatch]=useState(1000)
 const [clusterDelay,setClusterDelay]=useState(1000)
 const lastCluster=useRef('')
 const [batch,setBatch]=useState(1000)
 const [delay,setDelay]=useState(1000)
 const [confirm,setConfirm]=useState('')
 const [ruleDraft,setRuleDraft]=useState<Obj|null>(null)
 const initialized=useRef(false)
 const lastTask=useRef('')
 const loading=useRef(false)
 async function refresh(){
  if(!active||loading.current)return
  loading.current=true
  try{
   const data=await api(root)
   setView(data)
   if(!initialized.current&&data.data_as_of>0&&data.coverage_start>0){
    initialized.current=true
    const to=Math.floor(data.data_as_of/60)*60
    const from=Math.max(to-86400,Math.ceil(data.coverage_start/60)*60)
    const job=data.cluster
    setStart(asInput(job?.start||from));setEnd(asInput(job?.end||to))
   }
   const job=data.cluster
   if(job?.id&&lastCluster.current!==job.id){lastCluster.current=job.id;setBackfill(!!job.backfill);setClusterBatch(job.batch_size||1000);setClusterDelay(job.interval_ms||1000)}
   const rec=data.records?.[0]
   if(rec&&lastTask.current!==rec.id){lastTask.current=rec.id;setConfirm('');setBatch(rec.batch_size||1000);setDelay(rec.interval_ms||1000)}
  }catch(e){setError(message(e))}
  finally{loading.current=false}
 }
 useEffect(()=>{if(selectedWindow?.start&&selectedWindow?.end){initialized.current=true;setStart(asInput(selectedWindow.start));setEnd(asInput(selectedWindow.end))}},[selectedWindow])
 useEffect(()=>{if(!active){setConfirm('');setForceRecheck(false);setRuleDraft(old=>old?{...old,confirm:''}:null);return}void refresh();const t=window.setInterval(()=>{if(!document.hidden)void refresh()},2000);return()=>window.clearInterval(t)},[active,refreshToken])
 useEffect(()=>{
  if(!active||!cleanupSection)return
  let disposed=false,timer:ReturnType<typeof setTimeout>|undefined
  async function loadAudit(){try{const next=await api(root+'/audit?offset='+auditOffset+'&limit=50');if(!disposed){setAudit(next);setAuditError('');if(auditOffset>0&&auditOffset>=next.total)setAuditOffset(Math.max(0,Math.floor(Math.max(0,next.total-1)/50)*50))}}catch(e){if(!disposed)setAuditError(message(e))}finally{if(!disposed)timer=setTimeout(loadAudit,5000)}}
  void loadAudit();return()=>{disposed=true;if(timer)clearTimeout(timer)}
 },[active,cleanupSection,auditOffset,refreshToken,view?.audit_total])
 async function act(path:string,body:Obj){
  if(!active||busy)return false
  setBusy(true);setError('')
  try{await post(root+path,body);await refresh();return true}catch(e){setError(message(e));return false}finally{setBusy(false)}
 }
 const cluster=view?.cluster
 const rules:Obj[]=view?.rules||[]
 const ruleFor=(fp:string)=>rules.find(r=>r.fingerprint===fp&&(!view?.rule_source_identity||r.source_identity===view.rule_source_identity))
 const editRule=(r:Obj)=>{setRuleDraft({...r,action:'save',confirm:''});onCleanup?.()}
 const openRule=(item:Obj)=>{const existing=ruleFor(item.fingerprint);if(existing)editRule(existing);else {setRuleDraft({action:'save',id:'',cluster_id:cluster.id,fingerprint:item.fingerprint,interval_minutes:10,enabled:false,include_history:false,confirm:''});onCleanup?.()}}
 const changeRule=(k:string,value:any)=>setRuleDraft(old=>old?{...old,[k]:value}:null)
 const existingRule=rules.find(r=>r.id===ruleDraft?.id)
 const ruleNeedsConfirm=!!ruleDraft?.enabled&&!existingRule?.enabled
 const validRule=!!ruleDraft&&Number.isInteger(ruleDraft.interval_minutes)&&ruleDraft.interval_minutes>=5&&ruleDraft.interval_minutes<=1440&&(!ruleDraft.enabled||view?.write_enabled)&&(!ruleNeedsConfirm||ruleDraft.confirm==='ENABLE AUTO CLEANUP')
 const rec=view?.records?.[0]
 const processing=rec&&isActiveState(rec.state)
 const ready=rec?.state==='ready'
 const locked=processing||ready
 const clusterActive=!!cluster&&isActiveState(cluster.state)
 const validClusterPace=Number.isInteger(clusterBatch)&&clusterBatch>=100&&clusterBatch<=1000&&Number.isInteger(clusterDelay)&&clusterDelay>=1000&&clusterDelay<=60000
 const clusterAction=(action:string)=>void act('/clusters/control',{id:cluster.id,action,batch_size:clusterBatch,interval_ms:clusterDelay})
 const validPace=Number.isInteger(batch)&&batch>=100&&batch<=1000&&Number.isInteger(delay)&&delay>=1000&&delay<=60000
 const action=(a:string)=>void act('/control',{id:rec.id,action:a,batch_size:batch,interval_ms:delay})
 const windowValid=!!start&&!!end&&fromInput(end)>fromInput(start)&&fromInput(end)-fromInput(start)<=31*86400&&!!view?.snapshot_id&&fromInput(start)>=(view?.coverage_start||0)&&fromInput(end)<=(view?.data_as_of||0)
 return <div className="error-governance space-y-4">
  <div className="rounded-lg border border-line bg-white p-4 text-sm leading-6 text-muted">
   错误指纹随现有日志同步提取，聚类与索引保存在分析站本地 DuckDB，不要求开启正文归档。常规统计不连接 PG；仅手动补采旧指纹、清理预检、人工确认或已授权定时规则的删除才限速访问现有 PG 日志。不会新增 PG 表、字段或索引，也不会删除 DuckDB / Parquet 历史。
  </div>
  {error&&<div role="alert" className="rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-800">{error}<button className="ml-3 underline" onClick={()=>setError('')}>关闭</button></div>}
  {!view&&<Panel title="错误日志治理"><p className="p-5 text-sm text-muted">读取状态…</p></Panel>}
  {view&&!view.available&&<Panel title="错误日志治理"><p className="p-5 text-sm text-muted">仅支持具备持久化运行配置的镜像模式。</p></Panel>}
  {view?.available&&<>
   {cleanupSection&&!view.write_enabled&&<div className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-800">当前允许只读统计与预检。实际删除须部署时设置 ANALYTICS_PG_MAINTENANCE_ENABLED=1 并重启，且数据源账号需具备 logs 的 DELETE 权限及 PG 健康统计可见性。</div>}
   {view.audit_failed&&<div role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-800">审计写入失败，已禁止继续操作。</div>}
   {fingerprintSection&&<Panel title="本地 DuckDB 错误聚类" extra={<Btn disabled={busy} onClick={()=>void refresh()}>刷新状态</Btn>}>
    <div className="space-y-4 p-4">
     <div className="flex flex-wrap items-end gap-3">
      <label className="grid gap-1 text-xs text-muted">开始时间（北京时间）<input type="datetime-local" className={fieldClass} value={start} onChange={e=>setStart(e.target.value)}/></label>
      <label className="grid gap-1 text-xs text-muted">结束时间（不含）<input type="datetime-local" className={fieldClass} value={end} onChange={e=>setEnd(e.target.value)}/></label>
      <Btn primary disabled={busy||!!locked||!windowValid||clusterActive||!validClusterPace} onClick={()=>void act('/clusters',{start:fromInput(start),end:fromInput(end),batch_size:clusterBatch,interval_ms:clusterDelay,backfill})}>{backfill?'补采并统计':'本地统计错误'}</Btn>
     </div>
     <p className="text-xs text-muted">本地覆盖：{shanghai(view.coverage_start)} — {shanghai(view.data_as_of)}（结束时间不含）</p>
     {!view.snapshot_id&&<p className="text-sm text-amber-800">请等待分析站首次同步。</p>}
     <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={backfill} disabled={clusterActive||!!locked} onChange={e=>setBackfill(e.target.checked)}/>补采历史缺失指纹（按本地候选 ID 低速只读 PG，成功后本地缓存，下次无需补采）</label>
     {(backfill||clusterActive&&cluster.backfill)&&<div className="flex flex-wrap items-end gap-3">
      <label className="grid gap-1 text-xs text-muted">补采每批最多核验行数（100–1000）<input className={fieldClass} type="number" min={100} max={1000} step={100} value={clusterBatch} onChange={e=>setClusterBatch(Number(e.target.value))}/></label>
      <label className="grid gap-1 text-xs text-muted">补采批次间隔（ms，1000–60000）<input className={fieldClass} type="number" min={1000} max={60000} step={1000} value={clusterDelay} onChange={e=>setClusterDelay(Number(e.target.value))}/></label>
      {clusterActive&&<Btn disabled={busy||!validClusterPace} onClick={()=>clusterAction('pace')}>应用补采限速</Btn>}
     </div>}
     {clusterActive&&<div className="space-y-3 rounded-lg border border-line p-3">
      <strong>{states[cluster.state]||cluster.state}</strong>
      <Progress value={cluster.slices_done||0} total={cluster.slices_total||1} label="本地 DuckDB 分片进度"/>
      <div className="flex flex-wrap gap-4 text-sm"><span>已统计 {pretty(cluster.total)} 条</span><span>指纹 {pretty(cluster.groups)} 种</span><span>分片 {pretty(cluster.slices_done)} / {pretty(cluster.slices_total)}</span>{cluster.backfill&&<><span>已补采核验 {pretty(cluster.backfilled)} 条</span><span>补采速度 {pretty(cluster.rate)} 行/秒</span><span>最近批次 {pretty(cluster.last_ms)} ms</span></>}</div>
      {cluster.reason&&<p role="status" className="text-sm text-amber-800">{reasons[cluster.reason]||cluster.reason}</p>}
      <div className="flex flex-wrap gap-2">{cluster.state!=='paused'&&<Btn disabled={busy||cluster.reason==='ERROR_CLUSTER_CANCEL_REQUESTED'} onClick={()=>clusterAction('pause')}>暂停统计（本批结束后）</Btn>}{cluster.state==='paused'&&<Btn disabled={busy} onClick={()=>clusterAction('resume')}>继续统计</Btn>}<Btn disabled={busy||cluster.reason==='ERROR_CLUSTER_CANCEL_REQUESTED'} onClick={()=>clusterAction('cancel')}>取消统计</Btn></div>
      <p className="text-xs text-muted">本地统计按完成的分片计进度，使用现有 DuckDB 资源预算。仅勾选补采时才访问 PG，补采批次低速执行，负载异常时暂停。</p>
     </div>}
     {cluster?.state==='canceled'&&<p className="text-sm text-muted">统计已取消，没有执行删除。</p>}
     {cluster?.state==='failed'&&<p role="alert" className="text-sm text-rose-700">{reasons[cluster.error]||cluster.error}</p>}
     {cluster?.state==='ready'&&<>
      <div className="flex flex-wrap gap-5 text-sm"><span>本地归档错误 <strong className="num">{pretty(cluster.total)}</strong></span><span>错误指纹 <strong className="num">{pretty(cluster.groups)}</strong></span><span>未分类 <strong className="num">{pretty(cluster.missing)}</strong></span></div>
      <p className="text-xs text-muted">{shanghai(cluster.start)} — {shanghai(cluster.end)}（本地快照统计完成于 {shanghai(cluster.finished_at)}）；最多展示 100 个最高频指纹。历史次数不会因 PG 清理而改变，PG 预检默认跳过已确认删除或不存在的记录，仅核验未确认候选。历史次数不是 PG 当前存量。</p>
      {cluster.legacy_missing>0&&<div className="rounded-lg bg-amber-50 p-3 text-sm text-amber-800">还有 {pretty(cluster.legacy_missing)} 条历史错误尚未提取指纹。可勾选上面的「补采历史缺失指纹」重新统计，仅读取这些候选 ID。</div>}
      <label className="flex items-center gap-2 text-xs text-muted"><input type="checkbox" checked={forceRecheck} disabled={busy||!!locked} onChange={e=>setForceRecheck(e.target.checked)}/>强制重新核验（仅在 PG 数据恢复等情况下使用，将重置当前数据源的本地回执）</label>
      <div className="overflow-x-auto"><table className="eg-clusters"><thead><tr><th>错误指纹（动态 ID 已归一化）</th><th>状态码</th><th>本地历史次数</th><th>首次 / 最近出现</th><th>操作</th></tr></thead><tbody>
      {(cluster.items||[]).map((item:Obj)=><tr key={item.fingerprint}><td className="min-w-[220px] max-w-[640px] whitespace-pre-wrap break-all text-sm">{item.fingerprint}</td><td>{item.status||'—'}</td><td className="num">{pretty(item.count)}</td><td className="whitespace-nowrap text-xs">{shanghai(item.first)}<br/>{shanghai(item.last)}</td><td><div className="eg-actions"><Btn disabled={busy||!!locked||clusterActive||cluster.state!=='ready'||view.audit_failed||!item.cleanable} onClick={async()=>{if(forceRecheck&&!window.confirm('确认重置此数据源的清理回执并重新核验？此操作不删除 PG 日志，但可能耗时较长。'))return;const ok=await act('/preview',{cluster_id:cluster.id,fingerprint:item.fingerprint,start:cluster.start,end:cluster.end,...(forceRecheck?{force_recheck:true}:{})});setForceRecheck(false);if(ok)onCleanup?.()}}>PG 清理预检</Btn>{item.cleanable&&<Btn disabled={busy||view.audit_failed||view.rule_error} onClick={()=>openRule(item)}>{ruleFor(item.fingerprint)?'配置定时规则':'定时清理'}</Btn>}{item.cleanable&&onAlert&&<Btn onClick={()=>onAlert({kind:'fingerprint',value:item.fingerprint})}>设告警</Btn>}{!item.cleanable&&<p className="text-xs text-muted">正文脱敏、截断或过长，不可清理</p>}</div></td></tr>)}
      </tbody></table>{!cluster.items?.length&&<p className="p-4 text-sm text-muted">该时间段暂无可展示的错误指纹。</p>}</div>
     </>}
    </div>
   </Panel>}
   {cleanupSection&&<>
   <Panel title="自动清理规则">
    <div className="space-y-4 p-4">
     <p className="text-sm text-muted">每条规则仅授权一个完整归一化错误指纹，默认停用。启用后分析站服务端独立运行，不需要保持页面打开。停用规则立即请求取消其未完成任务，已提交的删除不可撤销。</p>
     {view.rule_error&&<p role="alert" className="rounded bg-rose-50 p-3 text-sm text-rose-800">本地规则文件不可用，自动清理已停止；请检查配置卷。</p>}
     {!rules.length&&<p className="text-sm text-muted">暂无定时规则，请在聚类结果中选择「定时清理」。</p>}
     {rules.map(r=><div key={r.id} className="space-y-2 rounded-lg border border-line p-3 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-2"><strong className="min-w-0 break-all">{r.fingerprint}</strong><span className={r.enabled?'font-medium text-teal-700':'text-muted'}>{r.enabled?'已启用':'已停用'}</span></div>
      <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted"><span>每 {r.interval_minutes} 分钟</span><span>下次：{r.enabled&&r.next_run?shanghai(r.next_run):'—'}</span><span>处理水位：{shanghai(r.cursor)}</span><span>最近删除 {pretty(r.last_deleted)} 条</span><span>状态：{states[r.last_state]||r.last_state||'未运行'}</span></div>
      {r.last_reason&&<p className="text-xs text-amber-800">{reasons[r.last_reason]||r.last_reason}</p>}
      {view.rule_source_identity&&r.source_identity!==view.rule_source_identity&&<p className="text-xs text-amber-800">规则属于此前的数据源，不能在当前数据源启用。</p>}
      <div className="flex flex-wrap gap-2"><Btn disabled={busy||view.rule_error||!!(view.rule_source_identity&&r.source_identity!==view.rule_source_identity)} onClick={()=>editRule(r)}>配置规则</Btn>{r.enabled&&<Btn disabled={busy||view.rule_error} onClick={()=>void act('/rules',{action:'disable',id:r.id})}>停用规则</Btn>}</div>
     </div>)}
     {ruleDraft&&<div className="space-y-3 rounded-lg border border-line bg-slate-50 p-4" data-testid="error-auto-rule-editor">
      <strong>配置定时清理</strong><p className="break-all text-sm">{ruleDraft.fingerprint}</p>
      <label className="grid max-w-xs gap-1 text-sm">清理间隔（分钟，5–1440）<input className={fieldClass} type="number" min={5} max={1440} step={1} value={ruleDraft.interval_minutes} onChange={e=>changeRule('interval_minutes',Number(e.target.value))}/></label>
      <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={ruleDraft.enabled} disabled={!view.write_enabled} onChange={e=>changeRule('enabled',e.target.checked)}/>启用定时清理</label>
      {!ruleDraft.id&&<label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={ruleDraft.include_history} onChange={e=>changeRule('include_history',e.target.checked)}/>同时纳入从本次统计开始时间起的已归档历史（{shanghai(cluster?.start)}）</label>}
      <p className="text-xs leading-5 text-muted">默认从创建规则时的同步水位开始。历史缺失指纹请先手动补采；规则不会自行读取全部 PG 正文。重新启用已停用规则将从保存的处理水位继续。</p>
      {ruleNeedsConfirm&&<div className="space-y-2 rounded border border-amber-200 bg-amber-50 p-3 text-sm"><p>启用即授权该指纹按计划自动删除 PG 记录，后续每次不再弹窗确认；其他指纹和消费日志不在授权范围内。</p><label className="grid gap-1">请输入 ENABLE AUTO CLEANUP<input className={fieldClass} value={ruleDraft.confirm||''} autoComplete="off" onChange={e=>changeRule('confirm',e.target.value)}/></label></div>}
      <div className="flex flex-wrap gap-2"><Btn primary disabled={busy||!validRule||view.rule_error||view.audit_failed} onClick={async()=>{if(await act('/rules',{action:'save',id:ruleDraft.id||'',cluster_id:ruleDraft.cluster_id||'',fingerprint:ruleDraft.fingerprint,interval_minutes:ruleDraft.interval_minutes,enabled:!!ruleDraft.enabled,include_history:!!ruleDraft.include_history,confirm:ruleDraft.confirm||''}))setRuleDraft(null)}}>保存规则</Btn><Btn disabled={busy} onClick={()=>setRuleDraft(null)}>取消配置</Btn></div>
     </div>}
     <p className="text-xs leading-5 text-muted">自动任务共用现有 PG 写入开关与单任务限速保护，每批默认 500 条、间隔 1 秒，单轮最多 5 万候选；按同步水位增量前进并保留 10 分钟重叠核验。手动任务或统计运行时不并发。连续三次失败、提交结果不确定或运行中断时自动停用。</p>
    </div>
   </Panel>
   <Panel title="PG 清理任务">
    <div className="space-y-4 p-4">
     {!rec&&<p className="text-sm text-muted">请先从本地错误聚类选择需要清理的类型，按本地候选 ID 到 PG 核验，预检不会删除任何日志。</p>}
     {rec&&<>
      <div className="flex flex-wrap items-center justify-between gap-2"><strong>{rec.trigger==='scheduled'?'定时清理 · ':''}{states[rec.state]||rec.state}</strong><span className="text-xs text-muted">任务 ID：{rec.id}</span></div>
      <p className="break-all rounded-lg bg-slate-50 p-3 text-sm">{rec.fingerprint}</p>
      <p className="text-xs text-muted">目标 PG：{rec.database||'待检查'} · {shanghai(rec.start)} — {shanghai(rec.end)}（结束时间不含）</p>
      {rec.phase==='local'&&<p role="status" className="text-sm text-muted">正在准备本地候选并过滤已清理回执；仅获取 PG 数据源身份，不逐条核验历史记录。</p>}
      {rec.phase==='scan'&&<><Progress value={(rec.scanned||0)+(rec.receipt_skipped||0)} total={rec.candidate_count||1} label="候选处理进度"/><p className="text-sm">本地候选 {pretty(rec.candidate_count)} 条；回执跳过 {pretty(rec.receipt_skipped||0)} 条；本次 PG 实际核验 {pretty(rec.scanned||0)} 条；当前匹配 {pretty(rec.count)} 条。</p></>}
      {rec.receipt_warning&&<p role="status" className="rounded-lg bg-amber-50 p-3 text-sm text-amber-800">{reasons[rec.receipt_warning]||rec.receipt_warning}</p>}
      {(ready||rec.state==='no_match'||rec.phase==='done')&&<p className="text-sm text-muted">历史候选 {pretty(rec.candidate_count)} 条 · 回执跳过 {pretty(rec.receipt_skipped||0)} 条 · 本次 PG 核验 {pretty(rec.scanned||0)} 条</p>}
      {rec.state==='no_match'&&<div className="rounded-lg border border-line bg-slate-50 p-4 text-sm"><strong>预检结束：无匹配待清理记录</strong><p className="mt-1 text-xs text-muted">已结束任务，无需再次确认。回执是此前的删除或不存在证明，不是实时 PG 存量；数据恢复后请强制重新核验。</p></div>}
      {ready&&<div className="space-y-3 rounded-lg border border-amber-200 bg-amber-50 p-4">
       <strong>PG 预检完成：{pretty(rec.count)} 条</strong>
       <p className="text-sm">本地候选 {pretty(rec.candidate_count)} 条。清单只包含 PG 当前仍存在且匹配的记录 ID。删除时再次复核；新写入日志不会自动加入任务。清单有效期为 30 分钟。</p>
       {rec.count>0&&<label className="grid gap-1 text-sm">确认删除不可撤销，请输入 DELETE ERROR LOGS<input className={fieldClass} value={confirm} onChange={e=>setConfirm(e.target.value)} autoComplete="off"/></label>}
      </div>}
      {(rec.started_at>0||rec.phase==='delete'||(rec.phase==='done'&&rec.state!=='no_match'))&&<>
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
        {processing&&['delete','scan'].includes(rec.phase)&&rec.state!=='paused'&&<Btn disabled={busy} onClick={()=>action('pause')}>暂停（本批结束后）</Btn>}
        {rec.state==='paused'&&<Btn primary disabled={busy} onClick={()=>action('resume')}>继续（先检查 PG）</Btn>}
        <Btn disabled={busy} onClick={()=>action('cancel')}>{ready?'放弃预检':'取消任务'}</Btn>
       </div>
      </>}
      <p className="text-xs leading-5 text-muted">负载保护使用 PG 活跃连接、表锁、复制状态及探测延迟；这不是直接的 CPU/I/O 测量。状态未知时暂停，连续两次健康后继续。已成功删除或在只读核验中确认不存在的记录会保存本地回执，后续手动和定时预检跳过。锁定、内容变化或提交不确定的行不会被标记已清理。PG 重启、数据源或表身份变化时自动失效；服务重启后需重新生成未完成的删除清单。</p>
     </>}
    </div>
   </Panel>
   <Panel title="清理审计（最近7天）" extra={<span className="text-xs text-muted">{pretty(audit?.total??0)} 条记录</span>}><p className="px-4 pt-3 text-xs text-muted">仅保留实际删除记录；正常零删除、无匹配和仅预检不入审计。提交结果不确定不视为零删除。按完成时间保留最近7天，清理回执独立保存。</p>{auditError&&<p role="alert" className="p-3 text-sm text-rose-700">{auditError}</p>}<div className="overflow-x-auto"><table><thead><tr><th>完成时间</th><th>触发方式</th><th>错误类型</th><th>预检匹配</th><th>已删除</th><th>跳过</th><th>状态</th></tr></thead><tbody>{(audit?.items||[]).map((x:Obj)=><tr key={x.id}><td className="whitespace-nowrap">{shanghai(x.finished_at||x.created_at)}</td><td>{x.trigger==='scheduled'?'定时':'手动'}</td><td className="max-w-[500px] break-all">{x.fingerprint}</td><td className="num">{pretty(x.count)}</td><td className="num">{x.in_flight?'至少 '+pretty(x.deleted)+'（提交未知）':pretty(x.deleted)}</td><td className="num">{pretty(x.skipped)}</td><td>{states[x.state]||x.state}</td></tr>)}</tbody></table>{audit&&!audit.items?.length&&<p className="p-4 text-sm text-muted">最近7天暂无清理审计记录</p>}{!audit&&!auditError&&<p className="p-4 text-sm text-muted">读取审计记录…</p>}</div><div className="flex flex-wrap items-center justify-end gap-2 border-t border-line p-3 text-xs text-muted"><span>{audit?.total?Math.min(auditOffset+1,audit.total)+'–'+Math.min(auditOffset+50,audit.total)+' / '+audit.total:'0 / 0'}</span><Btn disabled={auditOffset===0} onClick={()=>setAuditOffset(n=>Math.max(0,n-50))}>上一页</Btn><Btn disabled={!audit||auditOffset+50>=audit.total} onClick={()=>setAuditOffset(n=>n+50)}>下一页</Btn></div></Panel>
   </>}
  </>}
 </div>
}
