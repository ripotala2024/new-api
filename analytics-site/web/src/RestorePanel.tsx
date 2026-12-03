import React,{useEffect,useState,useRef} from 'react'
import {formatBytes} from './ResourceDiagnostics'

type Obj=Record<string,any>
const timestamp=(n:number)=>n?new Date(n*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const active=(j:Obj|null)=>!!j&&['queued','running','canceling'].includes(j.state)
export default function RestorePanel({status,target,api,post,reload,reportError,toast,Panel,Btn,Badge,Modal}:any){
 const [objects,setObjects]=useState<Obj[]>([]),[marker,setMarker]=useState(''),[staged,setStaged]=useState<Obj[]>([])
 const [job,setJob]=useState<Obj|null>(null),[file,setFile]=useState<File|null>(null),[busy,setBusy]=useState(false),[ack,setAck]=useState(false)
 const [uploading,setUploading]=useState(false),[lineage,setLineage]=useState(false),[activation,setActivation]=useState<Obj>({}),[selection,setSelection]=useState<Obj|null>(null)
 const [trustedDate,setTrustedDate]=useState(''),[trustedFrom,setTrustedFrom]=useState(''),[trustAck,setTrustAck]=useState(false)
 const [preflight,setPreflight]=useState<Obj|null>(null)
 const shanghaiDate=(n:number)=>n?new Date((n+8*3600)*1000).toISOString().slice(0,10):''
 const kindLabel:Obj={common:'普通日志',login:'登录日志',drawing:'绘图日志',task:'任务日志'}
 const [restartAccepted,setRestartAccepted]=useState(false),[restartError,setRestartError]=useState('')
 const [deleteSelection,setDeleteSelection]=useState<Obj|null>(null),[deleteAck,setDeleteAck]=useState(false)
 const [restoreBudget,setRestoreBudget]=useState<{memory_mb:number;threads:number;spill_mb:number}|null>(null)
 const alive=useRef(true)
 useEffect(()=>{alive.current=true;return()=>{alive.current=false}},[])
 const sync=status?.sync||{}
 const ceilings=status?.engine_budget_limits||{}
 const budget=restoreBudget||ceilings.default_bulk||{memory_mb:400,threads:1,spill_mb:8192}
 const budgetValid=Number.isInteger(budget.memory_mb)&&budget.memory_mb>=128&&budget.memory_mb<=(ceilings.max_memory_mb??512)&&Number.isInteger(budget.threads)&&budget.threads>=1&&budget.threads<=(ceilings.max_threads??1)&&Number.isInteger(budget.spill_mb)&&budget.spill_mb>=256&&budget.spill_mb<=65536
 const available=!restartAccepted&&status?.mode==='mirror'&&sync.paused&&!sync.running&&!sync.bulk_checkpoint&&!active(job)&&!uploading&&!busy&&ack&&!activation.pending&&!activation.invalid
 async function loadCloud(next=false){
  setBusy(true)
  try{const v=await api('/backups/cloud'+(next&&marker?'?marker='+encodeURIComponent(marker):''));if(alive.current){setObjects(o=>{const rows=(v.objects||[]).map((item:Obj)=>({...item,target_id:v.target_id}));return next&&o.every(item=>item.target_id===v.target_id)?[...o,...rows]:rows});setMarker(v.next_marker||'')}}
  catch(e:any){reportError(e.message)}finally{if(alive.current)setBusy(false)}
 }
 async function removeCloudBackup(){
  const item=deleteSelection
  if(!item||!deleteAck||busy||active(job)||uploading)return
  setBusy(true)
  try{
   const result=await post('/admin/backup/delete',{target:'s3',target_id:item.target_id,key:item.key,etag:item.etag,bytes:item.bytes,ack:'delete-backup'})
   if(!result.deleted)throw new Error('删除结果未确认')
   setObjects(old=>old.filter(o=>o.key!==item.key||o.target_id!==item.target_id));setDeleteSelection(null)
   toast(result.history_warning?'云端备份已删除，本地历史记录更新失败，请刷新核对':'所选云端备份已删除',result.history_warning?'warning':'success')
   await reload()
  }catch(e:any){reportError(e.message)}finally{setBusy(false)}
 }
 async function loadStaged(){
  try{const v=await api('/backups/staged');if(alive.current){setStaged(v.staged||[]);setActivation(v.activation||{})}}catch(e:any){reportError(e.message)}
 }
 async function refreshJobs(jobID?:string){
  try{
   let id=jobID
   if(!id){const all:Obj[]=await api('/query-jobs');id=all.filter(j=>['backup-restore','backup-prepare','backup-preflight'].includes(j.operation)).sort((a,b)=>b.started-a.started)[0]?.id}
   if(!id)return
   const current=await api('/query-jobs/'+id)
   if(alive.current)setJob(current)
  }catch(e:any){if(alive.current)reportError(e.message)}
 }
 useEffect(()=>{loadStaged();refreshJobs()},[])
 useEffect(()=>{
  if(!active(job))return
  const timer=setInterval(()=>refreshJobs(job?.id),1200);return()=>clearInterval(timer)
 },[job?.id,job?.state])
 useEffect(()=>{if(job?.state==='success'&&job.operation==='backup-preflight'&&job.result?.retention_token){const p=job.result;setPreflight(p);setTrustedFrom(p.suggested_from_date||'');setTrustedDate('');setTrustAck(false)}if(job?.state==='success'||job?.state==='failed'||job?.state==='canceled'){loadStaged();reload()}},[job?.id,job?.state])
 async function restoreCloud(key:string){
  if(!available)return
  setBusy(true)
  try{setJob(await post('/admin/backup/restore/cloud',{key}));toast('云端恢复任务已提交；只写入独立暂存目录。')}
  catch(e:any){reportError(e.message)}finally{setBusy(false)}
 }
 async function inspectRange(item:Obj){
  if(!available||item.prepared)return
  setBusy(true);setPreflight(null);setTrustAck(false);setTrustedFrom('');setTrustedDate('')
  try{setJob(await post('/admin/backup/restore/preflight',{directory:item.directory.split('/').pop(),expected_source:item.source_identity,snapshot_id:item.snapshot_id}));toast('数据范围预检任务已提交')}
  catch(e:any){reportError(e.message)}finally{setBusy(false)}
 }
 const matchesPreflight=(item:Obj)=>!!preflight&&preflight.directory===item.directory&&preflight.snapshot_id===item.snapshot_id
 const minDate=preflight?shanghaiDate(Math.ceil((preflight.coverage_start+8*3600)/86400)*86400-8*3600):''
 const rangeValid=!!preflight&&!!trustedFrom&&!!trustedDate&&trustedFrom>=minDate&&trustedDate<=preflight.max_until_date&&trustedFrom<trustedDate
 async function prepare(item:Obj){
  if(!available||!lineage||item.prepared||!matchesPreflight(item)||!rangeValid||!trustAck||!budgetValid)return
  setBusy(true)
  try{setJob(await post('/admin/backup/restore/prepare',{directory:item.directory.split('/').pop(),expected_source:item.source_identity,ack:'same-source-lineage',resources:budget,trusted_from_date:trustedFrom,trusted_until_date:trustedDate,expected_snapshot:preflight!.snapshot_id,expected_target:preflight!.target_identity,retention_token:preflight!.retention_token}));toast('可信区间校验任务已提交')}
  catch(e:any){reportError(e.message)}finally{setBusy(false)}
 }
 async function requestRestoreRestart(result:Obj){
  if(!result.restart_available||!result.pending||result.invalid||!result.expected_snapshot||!result.selected_root)return
  setRestartError('')
  try{
   const kube=await api('/admin/config/k3s')
   if(!kube.enabled||kube.error||!kube.resource_version)throw new Error('K3s 授权或配置连接不可用')
   await post('/admin/config/k3s/restart',{resource_version:kube.resource_version,confirm:true,restore_snapshot_id:result.expected_snapshot,restore_directory:result.selected_root})
   setRestartAccepted(true)
   toast('已提交分析站重启请求；重新登录后核对恢复结果')
  }catch(e:any){
   setRestartError(e.message||'无法确认重启请求')
   // The selection is already durable. Do not resend activation or claim
   // that the data has been restored when Pod deletion was not confirmed.
   reportError('恢复已安排，但重启未确认。可刷新状态后重试或手动重启分析站。')
  }
 }
 async function activate(){
  if(!available||!selection||!activation.enabled)return
  setBusy(true);setRestartError('')
  try{
   const result=await post('/admin/backup/restore/activate',{directory:selection.directory.split('/').pop(),snapshot_id:selection.snapshot_id,ack:'activate-on-restart'})
   setActivation(result);setSelection(null)
   toast('恢复任务已安排，等待重启发布主目录')
   if(result.restart_available)await requestRestoreRestart(result)
  }catch(e:any){reportError(e.message);await loadStaged()}finally{setBusy(false)}
 }
 async function retryRestoreRestart(){
  if(busy||restartAccepted||!activation.pending||activation.invalid||!ack||!sync.paused||sync.running||sync.bulk_checkpoint||active(job))return
  setBusy(true)
  try{await requestRestoreRestart(activation)}finally{setBusy(false)}
 }
 async function upload(){
  if(!available||!file)return
  if(file.size>5*1024*1024*1024){reportError('单个压缩归档不得超过 5 GiB');return}
  setUploading(true)
  try{
   const result=await api('/admin/backup/restore/upload',{method:'POST',headers:{'Content-Type':'application/gzip'},body:file})
   toast('已生成独立恢复目录，尚未激活');setStaged(v=>[result,...v]);await loadStaged();await reload()
  }catch(e:any){reportError(e.message)}finally{setUploading(false)}
 }
 const restoreErrors:Obj={RESTORE_NO_OVERLAP:'选定范围内存在无可验证重叠记录的日志类别，请核对保留区间',RESTORE_TOO_FEW_ANCHORS:'普通日志重叠区间内不足两条独立锚点',RESTORE_PREFLIGHT_CHANGED:'暂存快照、目标身份或 PG 最早保留日期变化，请重新预检',RESTORE_PREFLIGHT_REQUIRED:'请先检测备份与 PG 范围',RESTORE_RETENTION_QUERY_FAILED:'读取 PG 最早或最晚记录失败',RESTORE_ANCHOR_MISSING:'可信范围内缺少可校验的日志锚点',RESTORE_ANCHOR_MISMATCH:'目标 PG 的日志身份与备份锚点不一致',RESTORE_TARGET_CONNECTION_FAILED:'目标 PG 连接失败',RESTORE_PG_TIMEOUT:'目标 PG 查询超时',RESTORE_PG_LOCK_TIMEOUT:'目标 PG 锁等待超时',RESTORE_SCHEMA_MISMATCH:'Parquet 字段或查询结构不兼容',RESTORE_COLUMN_DECODE_FAILED:'恢复锚点字段解码失败',RESTORE_PARQUET_READ_FAILED:'Parquet 读取失败',RESTORE_STORAGE_PERMISSION:'存储权限不足',RESTORE_STORAGE_IO_FAILED:'磁盘读写失败',RESTORE_ENGINE_OPEN_FAILED:'暂存查询引擎初始化失败',RESTORE_ANCHOR_QUERY_FAILED:'读取本地锚点失败',RESTORE_TARGET_ANCHOR_QUERY_FAILED:'目标 PG 锚点查询失败',RESTORE_SOURCE_INVENTORY_FAILED:'目标 PG 表或权限检查失败',RESTORE_MANIFEST_OR_BINDING_FAILED:'暂存清单或绑定校验失败',RESTORE_TAIL_PROBE_FAILED:'目标 PG 空扫描尾部探测失败',RESTORE_PUBLISH_FAILED:'暂存绑定发布失败',QUERY_MEMORY_LIMIT:'查询内存不足',QUERY_SPILL_LIMIT:'临时磁盘预算不足',UNSAFE_ENGINE_BUDGET:'资源预算超出容器安全范围',SPILL_DISK_LOW:'临时磁盘空间不足'}
 const phase:Obj={waiting:'等待执行',cache:'准备恢复',restore_connect:'连接对象存储',restore_stream:'下载并流式校验解包',restore_verify:'校验恢复目录与快照',restore_bind:'校验来源交接',restore_inventory:'检查目标 PG 表和权限',restore_retention:'检测 PG 各类日志保留范围',restore_overlap:'核对可校验重叠区间',restore_manifest:'校验暂存清单与可信前缀',restore_anchor_open:'打开暂存 DuckDB 查询引擎',engine_wait:'等待查询槽',engine:'打开查询引擎',restore_anchor:'读取本地首尾锚点',restore_target_anchor:'目标 PG 锚点核对',restore_tail:'探测空扫描尾部',restore_publish:'发布暂存绑定快照',done:'已完成'}
 return <Panel title="恢复数据仓库" extra={<Badge tone="warn">独立目录 · 不覆盖在线数据</Badge>}>
  <div className="space-y-4 p-5" data-testid="restore-panel">
   <p className="text-sm leading-6 text-muted">从 COS / OSS / S3 直接下载归档或已发布对象快照，或上传本地归档。恢复与校验写入独立暂存目录，不切换在线 CURRENT；在这里确认同源并完成绑定，确认恢复到主目录后，K3s 已授权时自动请求重启分析站；其他环境手动重启即可。不会复制测试机资源设置。</p>
   {activation.enabled&&<div className="rounded-lg border border-line p-3 text-xs leading-6">
    <div>当前运行目录：<code className="break-all">{activation.running_root}</code></div>
    <div>固定主数据目录：<code className="break-all">{activation.next_root}</code></div>{activation.selected_root&&<div>已选择恢复暂存：<code className="break-all">{activation.selected_root}</code></div>}
    {activation.previous_root&&<div>回退目录：<code className="break-all">{activation.previous_root}</code></div>}
    {activation.pending&&<div className="space-y-2"><p className="font-medium text-amber-800">{restartAccepted?'已提交重启请求，恢复结果须重新登录核对。':'已安排恢复，等待分析站重启。'} 重启时替换固定主目录，之后从恢复水位向目标 PG 追平。</p>{restartError&&<p role="alert" className="text-rose-700">重启未确认：{restartError}</p>}{activation.restart_available&&activation.expected_snapshot&&!restartAccepted&&<Btn primary disabled={busy||!ack||!sync.paused||!!sync.running||!!sync.bulk_checkpoint||active(job)||!!activation.invalid} onClick={retryRestoreRestart}>重试安全重启</Btn>}{!restartAccepted&&<p className="text-muted">如不能在线重启，可正常重启 analytics-site；不要修改数据挂载或重复下载备份。</p>}</div>}
    {activation.invalid&&<p role="alert" className="text-rose-700">启用记录异常，请停止服务并核对数据目录。</p>}
   </div>}
   <label className="flex gap-2 text-sm"><input type="checkbox" checked={ack} onChange={e=>setAck(e.target.checked)}/>已暂停普通同步，并确认有足够磁盘空间及分析站维护窗口。</label>
   {target==='s3'&&<div className="space-y-3">
    <div className="flex flex-wrap justify-between items-center gap-2"><b className="text-sm">COS / OSS / S3 云端备份</b><Btn disabled={busy} onClick={()=>loadCloud()}>连接测试 / 刷新列表</Btn></div>
    {objects.length>0&&<ul aria-label="云端备份列表" className="divide-y divide-line rounded-lg border border-line">
     {objects.map(o=>{
      const filename=o.key.split('/').pop()||o.key
      const modified=Date.parse(o.modified)
      return <li key={o.key} className="min-w-0 space-y-2 p-3">
       <div className="grid min-w-0 items-start gap-3 sm:grid-cols-2 lg:grid-cols-[minmax(0,1fr)_10rem_7rem_auto]">
        <div className="min-w-0">
         <div className="truncate font-mono text-xs text-muted" title={o.snapshot_id}>{o.snapshot_id}</div>
         <div className="mt-1 truncate text-sm font-medium" title={filename}>{filename}</div>
        </div>
        <div className="min-w-0">
         <div className="text-xs text-muted">对象修改时间</div>
         <time className="mt-1 block break-all text-sm tabular-nums" dateTime={o.modified||undefined} title={o.modified}>{Number.isFinite(modified)?timestamp(modified/1000):o.modified||'—'}</time>
        </div>
        <div className="text-sm">
         <div className="text-xs text-muted">{o.format==='objects'?'清单大小（非整库）':'归档大小'}</div>
         <div className="mt-1 tabular-nums">{formatBytes(o.bytes)}</div>
        </div>
        <div className="lg:justify-self-end flex flex-wrap gap-2"><Btn disabled={!available} onClick={()=>restoreCloud(o.key)}>恢复至暂存目录</Btn><Btn danger disabled={busy||active(job)||uploading||!o.etag||!o.target_id||!!activation.pending||!!activation.invalid} onClick={()=>{setDeleteSelection(o);setDeleteAck(false)}}>删除</Btn></div>
       </div>
       <details className="text-xs text-muted">
        <summary className="w-fit cursor-pointer">查看完整 OSS / S3 路径</summary>
        <code className="mt-2 block select-all break-all rounded bg-slate-50 p-2">{o.key}</code>
       </details>
      </li>
     })}
    </ul>}
    {!objects.length&&<p className="text-xs text-muted">点击刷新读取当前 Bucket / Prefix（不依赖本机备份记录）。实际数据截止时间以恢复后的清单为准。</p>}
    {marker&&<Btn disabled={busy} onClick={()=>loadCloud(true)}>加载下一页</Btn>}
   </div>}
   <div className="flex flex-wrap items-end gap-3 border-t border-line pt-4">
    <label className="flex flex-1 flex-col gap-1 text-xs text-muted">本地归档（tar.gz）<input type="file" accept=".gz,.tgz,application/gzip" disabled={uploading} onChange={e=>setFile(e.target.files?.[0]||null)} className="rounded-lg border border-line p-2"/></label>
    <Btn disabled={!available||!file} onClick={upload}>{uploading?'上传并恢复中…':'上传并恢复'}</Btn>
   </div>
   {job&&<div className="rounded-lg border border-line p-3 space-y-2"><div className="flex justify-between"><b className="text-sm">{job.operation==='backup-preflight'?'数据范围预检':job.operation==='backup-prepare'?'来源校验':'云端恢复'}：{job.state}</b>{active(job)&&<Btn danger disabled={job.state==='canceling'} onClick={async()=>{try{setJob(await post('/query-jobs/'+job.id+'/cancel',{}))}catch(e:any){reportError(e.message)}}}>取消任务</Btn>}</div><p className="text-xs text-muted">{phase[job.phase]||job.phase}{job.total>0?' · '+job.done+' / '+job.total+(job.operation==='backup-prepare'||job.operation==='backup-preflight'?' 项':' 文件'):''}{job.error?' · '+(({RESTORE_TRUST_REQUIRED:'跨库恢复必须填写已核实的可信截止日期',RESTORE_TRUST_INVALID:'可信起止日期必须位于备份范围内且形成有效区间'} as Obj)[job.error]||restoreErrors[job.error]||job.error):''}</p>{job.error_detail&&<p className="text-xs text-rose-700 break-all">诊断位置：{job.error_detail} · {job.error}</p>}</div>}
   <div className="flex justify-between items-center"><b className="text-sm">暂存恢复目录</b><Btn onClick={loadStaged}>刷新</Btn></div>
   {staged.some(item=>!item.prepared)&&<div className="rounded-lg border border-line p-3 space-y-2"><div className="flex justify-between gap-2"><b className="text-sm">本次来源校验资源预算</b><Btn disabled={busy||active(job)} onClick={()=>setRestoreBudget(null)}>恢复推荐值</Btn></div><p className="text-xs text-muted">独立于普通同步，默认使用维护预算；可用临时磁盘 {formatBytes(ceilings.disk_free_bytes)}。不会修改日常配置。</p><div className="grid gap-2 sm:grid-cols-3">{([["memory_mb","DuckDB 内存 MB",128,ceilings.max_memory_mb??512],["threads","线程数",1,ceilings.max_threads??1],["spill_mb","临时磁盘 MB",256,65536]] as const).map(([key,label,min,max])=><label key={key} className="text-xs text-muted">{label}<input className="block w-full rounded border border-line px-2 py-2" type="number" min={min} max={max} step={1} disabled={busy||active(job)} value={budget[key]} onChange={e=>setRestoreBudget({...budget,[key]:Number(e.target.value)})}/></label>)}</div>{!budgetValid&&<p role="alert" className="text-xs text-rose-700">预算超出当前容器安全范围，请调整。</p>}</div>}
   {staged.some(item=>!item.prepared)&&<label className="flex gap-2 text-sm"><input type="checkbox" checked={lineage} onChange={e=>setLineage(e.target.checked)}/>确认备份与当前配置的目标 PG 属于同一逻辑数据库，站点 ID 保持一致。</label>}
   {staged.map(item=><div key={item.directory} className="rounded-lg border border-line p-3 space-y-2">
    <div className="flex flex-wrap justify-between gap-2"><b className="text-sm">{item.snapshot_id}</b><Badge tone={item.prepared?'good':'warn'}>{item.directory===activation.running_root?'当前运行目录':item.prepared?'已绑定 · 待启用':'待校验来源'}</Badge></div>
    <p className="text-xs text-muted">覆盖 {timestamp(item.coverage_start)} 至 {timestamp(item.data_as_of)}（不含）</p>
    <p className="break-all text-xs font-mono">{item.directory}</p>
    {!item.prepared&&<p className="break-all text-xs text-muted">源身份：{item.source_identity}</p>}
    <p className="text-xs leading-5 text-muted">来源校验通过后可恢复到固定主目录，旧仓库隔离保留，不参与后续追平。</p>
    {!item.prepared&&!!item.empty_tails?.length&&<div className="text-xs text-muted space-y-1"><b>备份中的空扫描尾部（非生产可信水位）</b>{item.empty_tails.map((t:Obj)=><p key={t.kind}>{({common:"使用日志",login:"登录日志",drawing:"绘图日志",task:"任务日志"} as Obj)[t.kind]}：{timestamp(t.empty_from)} 至 {timestamp(t.scanned_until)}</p>)}</div>}
    {item.replay_required&&<p className="text-xs text-amber-800">原覆盖 {timestamp(item.original_coverage_start||item.coverage_start)} 至 {timestamp(item.original_data_as_of)}；{item.trusted_data_from?"可信开始 "+timestamp(item.trusted_data_from)+"；":""}{item.trusted_data_until?"可信截止 "+timestamp(item.trusted_data_until)+"；":""}当前覆盖至 {timestamp(item.data_as_of)}。启用后先从目标 PG 追平，不要将未覆盖尾部用于账单。</p>}
    {!!item.tail_replay?.length&&<div className="rounded-lg bg-amber-50 p-3 text-xs text-amber-900 space-y-1"><b>目标 PG 在原扫描尾部发现记录，已回退补录游标</b>{item.tail_replay.map((t:Obj)=><p key={t.kind}>{({common:"使用日志",login:"登录日志",drawing:"绘图日志",task:"任务日志"} as Obj)[t.kind]}：从 {timestamp(t.from)} 补录，首条目标记录 {timestamp(t.first_target_record_at)}。</p>)}<p>启动后恢复普通同步或执行快速追平，即可按原去重规则写回记录。</p></div>}
    {!item.prepared&&<div className="space-y-3 border-t border-line pt-3">
     <Btn disabled={!available} onClick={()=>inspectRange(item)}>{matchesPreflight(item)?'重新检测数据范围':'检测备份与目标 PG 数据范围'}</Btn>
     {matchesPreflight(item)&&preflight&&<div className="space-y-3 rounded-lg border border-line bg-slate-50 p-3">
      <div className="flex flex-wrap justify-between gap-2"><b className="text-sm">范围预检结果</b><Badge tone={preflight.same_identity?'good':'warn'}>{preflight.same_identity?'来源标识一致':'跨源绑定'}</Badge></div>
      <p className="text-xs text-muted">检测于 {timestamp(preflight.observed_at)} · PG 最早/最晚为实际可见记录，并不证明区间连续或完整。</p>
      <p className="text-xs">备份覆盖 {timestamp(preflight.coverage_start)} 至 {timestamp(preflight.data_as_of)}（不含）</p>
      <div className="overflow-auto"><table className="w-full text-xs"><thead><tr><th>日志类别</th><th>备份非空分区日期</th><th>PG 最早记录</th><th>PG 最晚记录</th><th>范围差异</th></tr></thead><tbody>{(preflight.ranges||[]).map((r:Obj)=><tr key={r.kind}><td>{kindLabel[r.kind]||r.kind}</td><td>{r.backup_first_day?r.backup_first_day+' 至 '+r.backup_last_day:'无非空分区'}</td><td>{r.empty?'无记录':timestamp(r.first_at)}</td><td>{r.empty?'无记录':timestamp(r.last_at)}</td><td>{r.backup_first_day&&r.empty?<span className="text-rose-700">无法验证该类别</span>:r.backup_first_day&&r.backup_first_day<shanghaiDate(r.first_at)?<span className="text-amber-800">{r.backup_first_day} 至 {shanghaiDate(r.first_at)} 之前无 PG 可见记录</span>:r.backup_first_day?'需抽样校验':'无备份记录'}</td></tr>)}</tbody></table></div>
      {preflight.suggested_from_date&&<p className="text-xs text-muted">建议起始日（依据普通日志最早可见记录的日期）：<b>{preflight.suggested_from_date}</b>。当天可能只保留部分记录；可以选择更早的可信备份日期，不能将检测结果当作完整性证明。</p>}
      <div className="grid gap-3 sm:grid-cols-2"><label className="text-xs text-muted">可信开始日期（含，上海零点）<input aria-label="可信开始日期" type="date" min={minDate} max={trustedDate||preflight.max_until_date} value={trustedFrom} disabled={busy||active(job)} onChange={e=>{setTrustedFrom(e.target.value);setTrustAck(false)}} className="block w-full rounded-lg border border-line p-2 text-sm"/></label><label className="text-xs text-muted">可信截止日期（不含，上海零点）<input aria-label="可信截止日期" type="date" min={trustedFrom||minDate} max={preflight.max_until_date} value={trustedDate} disabled={busy||active(job)} onChange={e=>{setTrustedDate(e.target.value);setTrustAck(false)}} className="block w-full rounded-lg border border-line p-2 text-sm"/></label></div>
      <p className="text-xs text-muted">截止日期必须依据镜像与生产实际一致的时间点人工填写，系统不会自动把扫描水位当作可信截止。起止日期之外的分区不纳入新仓库。</p>
      {rangeValid&&<div className="space-y-2"><p className="text-sm font-medium">保留 {trustedFrom} 00:00 至 {trustedDate} 00:00（不含），随后从该截止水位追平，保留必要的重叠补录。</p>{(preflight.ranges||[]).filter((r:Obj)=>r.backup_first_day&&!r.empty&&trustedFrom<=shanghaiDate(r.first_at)).map((r:Obj)=><p key={r.kind} className="text-xs text-amber-800">{kindLabel[r.kind]}：早于 {timestamp(r.first_at)} 的备份记录无法通过目标 PG 复核；是否保留由可信范围确认决定。</p>)}<label className="flex gap-2 text-sm"><input type="checkbox" checked={trustAck} onChange={e=>setTrustAck(e.target.checked)}/>已核实所选历史区间可信，接受排除区间外数据及早期不可复核部分的风险，并确认目标 PG 保留需要重新追平的日志。</label></div>}
      <Btn primary disabled={!available||!lineage||!rangeValid||!trustAck||!budgetValid} onClick={()=>prepare(item)}>校验可信区间并准备启用</Btn>
     </div>}
    </div>}
    {item.prepared&&activation.enabled&&item.directory!==activation.running_root&&<Btn primary disabled={!available} onClick={()=>setSelection(item)}>恢复到主目录</Btn>}
    {item.prepared&&!activation.enabled?<p role="alert" className="text-xs text-amber-800">当前仓库布局不支持受控恢复。请先核对固定主数据目录及管理卷，不要将挂载指向暂存目录。</p>:null}
   </div>)}
   {!staged.length&&<p className="text-xs text-muted">暂无完整暂存包；取消或失败的任务不会发布数据。</p>}
   {deleteSelection&&<Modal title="删除所选云端备份" onClose={()=>{if(!busy)setDeleteSelection(null)}}><div className="space-y-3 text-sm"><p className="break-all">{deleteSelection.key}</p><p>对象修改时间：{deleteSelection.modified||'—'} · {formatBytes(deleteSelection.bytes)}</p><p className="text-rose-700">{deleteSelection.format==='objects'?'只删除本次对象备份的发布清单，保留共享底层对象；该恢复点不再可用，不保证释放底层存储空间。':'删除该 tar.gz 归档，该恢复点不再可用。'} 不会删除主仓库、暂存恢复目录或其他备份。</p><label className="flex gap-2"><input type="checkbox" checked={deleteAck} onChange={e=>setDeleteAck(e.target.checked)}/>确认该恢复点不再需要，且已保留必要备份。</label><div className="flex justify-end gap-2"><Btn disabled={busy} onClick={()=>setDeleteSelection(null)}>取消</Btn><Btn danger disabled={busy||!deleteAck||active(job)||uploading} onClick={removeCloudBackup}>{busy?'删除中…':'确认删除'}</Btn></div></div></Modal>}
   {selection&&<Modal title="确认恢复到主目录" onClose={()=>{if(!busy)setSelection(null)}}><div className="space-y-4 text-sm"><p>重启分析站后将使用该快照替换固定主数据目录，恢复水位 {timestamp(selection.data_as_of)}。原仓库数据不参与合并，旧仓库独立归档；恢复水位之后由目标 PG 重新追平。</p><p className="text-xs text-muted">{activation.restart_available?'确认后安排恢复并请求安全重启分析站；若重启未确认，可在本页重试。':'确认后安排恢复，请正常重启分析站以发布主目录。'} 只影响分析站，已切流的对客接口短暂中断，不会重启 New API 或 PG。</p><div className="flex justify-end gap-2"><Btn disabled={busy} onClick={()=>setSelection(null)}>取消</Btn><Btn primary disabled={!available} onClick={activate}>{busy?'正在提交…':activation.restart_available?'确认恢复并重启':'确认恢复'}</Btn></div></div></Modal>}
  </div>
 </Panel>
}
