import React,{useEffect,useRef,useState} from 'react'
import {copyLogText} from './LogTable'
import {formatBytes} from './ResourceDiagnostics'
import PGMaintenancePanel from './PGMaintenancePanel'
import {pgMaintenanceAdvice} from './pg-maintenance-advice'

type Section<T>={ok:boolean;data?:T|null;error?:string}
type Identity={database:string;version:string;version_num:number;in_recovery:boolean;read_only:boolean;started_at:number;full_activity_visibility:boolean;pg_stat_statements_installed:boolean}
type Setting={name:string;value:string;unit?:string|null;source:string;context:string;min?:string|null;max?:string|null;pending_restart:boolean}
type Logs={estimated_rows:number|null;total_bytes:number;table_bytes:number;index_bytes:number;pages:number;visible_pages:number;visible_pct:number|null;live_rows:number|null;dead_rows:number|null;last_vacuum:number|null;last_autovacuum:number|null;last_analyze:number|null;last_autoanalyze:number|null;vacuum_count:number;autovacuum_count:number;analyze_count:number;autoanalyze_count:number;request_id_exists:boolean;request_id_stats:boolean|null;autovacuum_options:Record<string,string>}
type Index={table:string;name:string;method:string;valid:boolean;partial:boolean;keys:string[]|null;scans:number|null;size_bytes:number}
type Indexes={total:number;items:Index[]}
type Activity={full_visibility:boolean;other_clients:number;active_clients:number|null;open_transactions:number|null;idle_in_transaction:number|null;active_autovacuum:number|null;logs_conflicting_locks:number;logs_vacuum_running:boolean|null}
type Report={maintenance_advice?:{vacuum:{state:'recommended'|'not_needed'|'unknown'|'recheck';reason:string};analyze:{state:'recommended'|'not_needed'|'unknown'|'recheck';reason:string}};checked_at:number;connected:boolean;refresh_deferred?:boolean;source_site:string;source_identity?:string;error?:string;sections:{identity?:Section<Identity>;settings?:Section<Setting[]>;logs?:Section<Logs>;indexes?:Section<Indexes>;activity?:Section<Activity>}}
const stamp=(n:number|null|undefined)=>n!=null&&n>0?new Date(n*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'未记录 / 未知'
const num=(v:number|null|undefined)=>v==null?'未知':v.toLocaleString('zh-CN',{maximumFractionDigits:2})
const size=(v:number|null|undefined)=>v==null?'未知':formatBytes(v,true)
const truth=(v:boolean|null|undefined,yes='已确认',no='未满足')=>v==null?'无法确认':v?yes:no
const sectionName:Record<string,string>={identity:'目标与权限',settings:'PG 参数',logs:'logs 表维护状态',indexes:'索引目录',activity:'连接与锁'}
const checkSQL=`SELECT current_database() AS db, pg_is_in_recovery() AS is_replica;
SELECT name, setting, unit, source, context, pending_restart
FROM pg_settings
WHERE name IN ('autovacuum','autovacuum_vacuum_scale_factor','autovacuum_analyze_scale_factor','work_mem','max_connections');
SELECT c.relname, c.reloptions
FROM pg_class c
WHERE c.oid = to_regclass('public.logs');
-- NULL means insufficient visibility, never equivalent to zero.
WITH access AS (
  SELECT pg_has_role(current_user, 'pg_read_all_stats', 'USAGE') AS ok
)
SELECT ok AS can_check_other_sessions,
       CASE WHEN ok THEN (SELECT count(*) FROM pg_stat_activity
         WHERE pid <> pg_backend_pid() AND backend_type = 'client backend'
           AND state = 'active') END AS active_clients,
       CASE WHEN ok THEN (SELECT count(*) FROM pg_stat_activity
         WHERE pid <> pg_backend_pid() AND backend_type = 'client backend'
           AND xact_start IS NOT NULL) END AS open_transactions,
       CASE WHEN ok THEN (SELECT count(*) FROM pg_stat_activity
         WHERE pid <> pg_backend_pid() AND backend_type = 'autovacuum worker'
           AND state = 'active') END AS active_autovacuum,
       (SELECT count(*) FROM pg_locks
         WHERE pid IS DISTINCT FROM pg_backend_pid()
           AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
           AND relation = to_regclass('public.logs')
           AND mode IN ('ShareUpdateExclusiveLock','ShareLock','ShareRowExclusiveLock',
                        'ExclusiveLock','AccessExclusiveLock')) AS logs_conflicting_locks
FROM access;`
const vacuumSQL=`-- 仅在目标库、备份、停服、事务及锁检查全部人工确认后，
-- 使用有权限的独立 psql 会话逐条执行，不要放入事务块。
SET statement_timeout = '30min';
SET lock_timeout = '750ms';
SET vacuum_cost_delay = '10ms';
SET vacuum_cost_limit = 100;
SET maintenance_work_mem = '64MB';
VACUUM (PARALLEL 0, TRUNCATE FALSE) public.logs;`
const analyzeSQL=`-- 先确认 VACUUM 已完整结束或本次独立 ANALYZE 已获批准。
-- 单独会话执行；不自动重试。
BEGIN;
SET LOCAL statement_timeout = '90s';
SET LOCAL lock_timeout = '750ms';
SET LOCAL vacuum_cost_delay = '10ms';
SET LOCAL vacuum_cost_limit = 100;
ANALYZE public.logs (request_id);
COMMIT;`
const thresholdSQL=`-- 候选值，未通过本轮镜像效果验证。先保存当前 reloptions。
BEGIN;
SET LOCAL lock_timeout = '750ms';
SET LOCAL statement_timeout = '5s';
ALTER TABLE public.logs SET (
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);
COMMIT;`
const verifiedScript=`bash scripts/maintenance/new-api-pg-verified-maintenance.sh \\
  --context '<核实后的 context>' \\
  --expect-server '<核实后的 HTTPS API 地址>' \\
  --expect-node '<PG 所在节点>'`
const poolYAML=`# 合并到现有 New API Deployment 的容器 env，不要覆盖其他环境变量。
- name: SQL_MAX_OPEN_CONNS
  value: "30"
- name: SQL_MAX_IDLE_CONNS
  value: "10"`
const shmYAML=`# 合并至 PostgreSQL Deployment 的 spec.template.spec。
# 不要覆盖现有 volumes/containers 列表；先检查已有 /dev/shm 挂载。
volumes:
- name: newapi-maintenance-dshm
  emptyDir:
    medium: Memory
    sizeLimit: 1Gi
containers:
- name: postgres # 替换为实际容器名称
  volumeMounts:
  - name: newapi-maintenance-dshm
    mountPath: /dev/shm`
const deploymentChecks=`# 先选中正确的 kubeconfig/context。以下为原脚本默认名称，按实际替换。
kubectl -n newapi-master get deployment postgres new-api
kubectl -n newapi-master exec deployment/postgres -c postgres -- df -h /dev/shm
kubectl -n newapi-master exec deployment/new-api -- printenv SQL_MAX_OPEN_CONNS SQL_MAX_IDLE_CONNS SQL_MAX_LIFETIME
kubectl -n newapi-master get deployment postgres -o jsonpath='{.spec.template.spec.containers[*].resources}'`
const notes:Record<string,string>={
 shared_buffers:'基于 PG 容器资源评估；不是分析站内存。',
 effective_cache_size:'规划器估算；结合宿主可用缓存。',
 work_mem:'每个算子、并行工作进程可能分别消耗；无稳定收益证据。',
 maintenance_work_mem:'检修脚本单次会话为 64MB，不建议直接改全局。',
 max_connections:'结合 New API 池、其他实例及保留连接评估。',
 max_parallel_workers_per_gather:'7 日常规统计与长窗口排行结果不同，需单独压测。',
 max_parallel_workers:'结合实际 PG CPU 及其他负载。',
 jit:'此前无稳定收益，不统一开关。',
 autovacuum:'保持开启；表级设置也需检查。',
 autovacuum_vacuum_scale_factor:'全局值；可考虑仅 logs 表候选阈值。',
 autovacuum_analyze_scale_factor:'全局值；可考虑仅 logs 表候选阈值。',
 shared_preload_libraries:'检测扩展加载配置；修改可能需要 PG 重启。',
 track_io_timing:'监测能力；开启可能带来开销。'
}
function displaySetting(s:Setting){
 if(s.unit==='8kB'&&Number.isFinite(Number(s.value)))return size(Number(s.value)*8192)+' ('+s.value+' × 8 kB)'
 if(s.unit==='kB'&&Number.isFinite(Number(s.value)))return size(Number(s.value)*1024)+' ('+s.value+' kB)'
 return s.value===''?'（空）':s.value+(s.unit?' '+s.unit:'')
}
function leadingIndex(indexes:Indexes|undefined,table:string,keys:string[]):boolean|null{
 if(!indexes)return null
 if(indexes.items.some(i=>i.table===table&&i.method==='btree'&&i.valid&&!i.partial&&keys.every((k,n)=>i.keys?.[n]===k)))return true
 return indexes.total>indexes.items.length?null:false
}
function effectiveThreshold(logs:Logs|undefined,settings:Setting[],key:string):{value:string;source:string}{
 if(!logs)return {value:'未知',source:'未读取表级配置'}
 const table=logs.autovacuum_options?.[key]
 if(table!=null)return {value:table,source:'logs 表级覆盖'}
 const global=settings.find(s=>s.name===key)
 return global?{value:global.value,source:'继承 PG 参数'}:{value:'未知',source:'权限或版本限制'}
}
function Metric({label,value,sub}:any){return <div className="rounded-lg border border-line p-3"><div className="text-xs text-muted">{label}</div><div className="mt-2 break-all text-xl font-semibold tabular-nums">{value}</div>{sub&&<p className="mt-1 text-xs leading-5 text-muted">{sub}</p>}</div>}
function buildThresholdRollback(options:Record<string,string>):string|null{
 const commands:string[]=[]
 for(const key of ['autovacuum_vacuum_scale_factor','autovacuum_analyze_scale_factor']){
  if(!Object.prototype.hasOwnProperty.call(options,key)){commands.push('ALTER TABLE public.logs RESET ('+key+');');continue}
  const v=options[key];if(typeof v!=='string'||!/^(?:[0-9]+(?:\\.[0-9]*)?|\\.[0-9]+)(?:[eE][+-]?[0-9]+)?$/.test(v)||!Number.isFinite(Number(v))||Number(v)<0||Number(v)>100)return null
  commands.push('ALTER TABLE public.logs SET ('+key+' = '+v+');')
 }
 return ['BEGIN;',"SET LOCAL lock_timeout = '3s';","SET LOCAL statement_timeout = '15s';",...commands,'COMMIT;'].join('\\n')
}
function Command({title,text,desc,Btn,toast}:any){return <section className="space-y-2 rounded-lg border border-line p-3"><div className="flex flex-wrap items-center justify-between gap-2"><b className="text-sm">{title}</b><Btn onClick={async()=>{const copied=await copyLogText(text);toast(copied?'已复制，仅供人工执行':'复制失败，请选中文本复制')}}>复制</Btn></div>{desc&&<p className="text-xs leading-5 text-muted">{desc}</p>}<pre className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-md bg-slate-50 p-3 text-xs leading-5">{text}</pre></section>}

export default function PGHealthCenter({status,api,Panel,Btn,Badge,Modal,toast,reload,onOpenRuntime}:any){
 const [report,setReport]=useState<Report|null>(null),[tab,setTab]=useState('health'),[busy,setBusy]=useState(false),[error,setError]=useState('')
 const request=useRef<AbortController|null>(null)
 async function refresh(){
  if(request.current||status?.mode!=='mirror')return
  const controller=new AbortController();request.current=controller;setBusy(true);setError('')
  try{const v=await api('/admin/pg-health',{signal:controller.signal});if(request.current===controller)setReport(v)}
  catch(e:any){if(request.current===controller){setError(e.message||'检查失败');setReport(null)}}
  finally{if(request.current===controller){request.current=null;setBusy(false)}}
 }
 useEffect(()=>{if(status?.mode==='mirror')void refresh();return()=>{const c=request.current;request.current=null;c?.abort()}},[status?.mode])
 const section=<T,>(s:Section<T>|undefined):T|undefined=>s?.ok&&s.data!=null?s.data:undefined
 const identity=section(report?.sections.identity),logs=section(report?.sections.logs),settings=section(report?.sections.settings)||[],indexes=section(report?.sections.indexes),activity=section(report?.sections.activity)
 const requestIndex=leadingIndex(indexes,'logs',['request_id']),taskIndex=leadingIndex(indexes,'tasks',['updated_at','id']),pagingIndex=leadingIndex(indexes,'logs',['created_at','id'])
 const advice=pgMaintenanceAdvice(report,Math.floor(Date.now()/1000))
 const globalVacuum=settings.find(s=>s.name==='autovacuum')?.value
 const tableVacuum=logs?.autovacuum_options?.autovacuum_enabled
 const vacuumOff=globalVacuum==='off'||tableVacuum==='false'||tableVacuum==='off'||tableVacuum==='0'
 const vacuumKnown=globalVacuum!=null&&logs!=null
 const scale=effectiveThreshold(logs,settings,'autovacuum_vacuum_scale_factor'),analyzeScale=effectiveThreshold(logs,settings,'autovacuum_analyze_scale_factor')
 // A rollback is based on actual table overrides, never on global values.
 // No raw server value is interpolated unless it matches a bounded decimal.
 const rollbackSQL=logs?.autovacuum_options?buildThresholdRollback(logs.autovacuum_options):null
 const sync=status?.sync
 const paused=sync?.paused===true&&sync?.running===false&&!sync?.bulk_checkpoint
 // These are advisory observations, never an authorization or stop-service proof.
 const quiet=activity?.full_visibility===true&&activity.active_clients===0&&activity.open_transactions===0&&activity.active_autovacuum===0&&activity.logs_conflicting_locks===0&&activity.logs_vacuum_running===false
 const blocked=activity&&((activity.active_clients??0)>0||(activity.open_transactions??0)>0||(activity.active_autovacuum??0)>0||activity.logs_conflicting_locks>0||activity.logs_vacuum_running===true)
 const tabs=[['health','维护诊断'],['params','PG 参数'],['index','索引检查'],['deploy','部署配置'],['execute','在线维护执行']]
 function state(v:boolean|null|undefined,yes='已满足',no='需关注'){return <Badge tone={v==null?'neutral':v?'good':'warn'}>{truth(v,yes,no)}</Badge>}
 if(status?.mode!=='mirror')return <Panel title="PostgreSQL 健康检查与维护"><div className="p-5 text-sm text-muted">当前不是只读镜像模式，没有真实 PG 可检测。请先完成数据源配置。</div></Panel>
 return <div className="space-y-4" data-testid="pg-health-center">
  <Panel title="PostgreSQL 健康检查与维护" extra={<div className="flex items-center gap-2"><Badge>只读检测</Badge><Btn primary disabled={busy} onClick={refresh}>{busy?'检测中…':'刷新检测'}</Btn></div>}>
   <div className="space-y-3 p-5">
    <div className="flex flex-wrap items-center gap-3 text-sm"><span>来源：<b>{report?.source_site||'待读取'}</b></span><span>数据库：<b>{identity?.database||'未知'}</b></span><span>版本：<b>{identity?.version||'未知'}</b></span>{identity&&state(identity.in_recovery===false,'主库','恢复中 / 备库')}{identity&&state(identity.read_only,'只读事务','非只读 · 异常')}{state(report?.refresh_deferred&&!report.checked_at?null:report?.connected,report?.refresh_deferred?'上次连接正常':'连接正常','连接失败')}</div>
    <div className="text-xs text-muted">最后检测：{stamp(report?.checked_at)} · 30 秒内复用同次检测结果。读取实际生效来源，不读取待重启的配置；只查询系统目录及统计视图，不扫描业务日志表。</div>
    {report?.source_identity&&<p className="break-all text-xs text-muted">来源绑定指纹：{report.source_identity}</p>}
    {error&&<p role="alert" className="rounded bg-red-50 p-3 text-sm text-red-700">{error}</p>}
    {report?.refresh_deferred&&<p role="status" className="rounded bg-amber-50 p-3 text-xs text-amber-900">正在执行维护或其他检测，暂不发起新的 PG 查询。当前展示上次检测结果（如无则为未知），任务结束后可刷新。</p>}
    {report&&!report.connected&&!report.refresh_deferred&&<p role="alert" className="rounded bg-amber-50 p-3 text-xs text-amber-900">无法连接当前 PG，检查数据源 DSN、网络和凭据。以下状态不代表已满足。</p>}
    {report?.connected&&Object.entries(report.sections).some(([,s])=>!s.ok)&&<p className="rounded bg-amber-50 p-3 text-xs text-amber-900">部分检测不可用：{Object.entries(report.sections).filter(([,s])=>!s.ok).map(([k])=>sectionName[k]||k).join('、')}。可能为权限、版本或超时问题。</p>}
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
     <Metric label="日志表估算行数" value={num(logs?.estimated_rows)} sub="目录估计，不运行 COUNT(*)"/>
     <Metric label="表及索引总大小" value={size(logs?.total_bytes)} sub={'索引 '+size(logs?.index_bytes)}/>
     <Metric label="可见页比例（估算）" value={logs?.visible_pct==null?'未知':num(logs.visible_pct)+'%'} sub="非查询执行计划实测"/>
     <Metric label="其他活动连接" value={num(activity?.active_clients)} sub={activity?.full_visibility?'包含其他数据库的客户端':'权限不足时不显示 0'}/>
    </div>
   </div>
  </Panel>
  {status?.sync?.pg_maintenance_hold&&<div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-200 bg-amber-50 p-4 text-sm text-amber-900"><span>PG 维护执行中，普通同步、导入和数据源配置暂时锁定。</span><Btn onClick={()=>setTab('execute')}>查看维护任务</Btn></div>}
  <nav aria-label="PG 检测分类" className="flex flex-wrap gap-1 rounded-lg border border-line bg-white p-1">{tabs.map(([key,label])=><button key={key} type="button" aria-current={tab===key?'page':undefined} onClick={()=>setTab(key)} className={'rounded-md px-4 py-2 text-sm '+(tab===key?'bg-accent text-white':'text-muted hover:bg-slate-50')}>{label}</button>)}</nav>
  {tab==='health'&&<>
   <Panel title="已验证有效的维护项目"><div className="divide-y divide-line px-5">
    <div className="py-4 space-y-2"><div className="flex items-center justify-between gap-2"><b className="text-sm">普通 VACUUM · 可见页与精确计数</b><Badge tone={logs?.visible_pct==null?'neutral':logs.visible_pct<90?'warn':'good'}>{logs?.visible_pct==null?'无法判断':logs.visible_pct<90?'可见页偏低':'可见页较高'}</Badge></div><p className="text-xs leading-5 text-muted">上次普通维护：{stamp(logs?.last_vacuum)} · 自动维护：{stamp(logs?.last_autovacuum)} · 死元组估计：{num(logs?.dead_rows)}。90% 是关注提示线，不是强制执行或已验证的性能阈值。</p><p className="text-xs leading-5 text-muted">维护建议：{advice.vacuum.label} · {advice.vacuum.reason}</p><p className="text-xs text-muted">历史镜像 793 万行：固定 7 日 COUNT 从 4.599 秒到 84.059 ms，Heap Fetches 从 834,847 到 0。缓存条件不同，不能直接外推倍数。</p></div>
    <div className="py-4 space-y-2"><div className="flex items-center justify-between gap-2"><b className="text-sm">request_id 定向 ANALYZE</b>{logs?.request_id_exists===false?state(false,'列存在','request_id 列缺失'):state(logs?.request_id_stats,'列统计存在','列统计缺失')}</div><p className="text-xs leading-5 text-muted">最后 ANALYZE：{stamp(logs?.last_analyze)} · 自动分析：{stamp(logs?.last_autoanalyze)} · 索引前缀 {truth(requestIndex,'存在','未发现')}。统计存在不代表规划器一定使用索引；旧版应用迁移可能导致统计丢失。</p><p className="text-xs text-muted">历史镜像同一不命中 Request ID 查询由 2 秒超时改善至 0.026 ms（共享缓冲命中样本）。</p></div>
    <div className="py-4 space-y-2"><div className="flex items-center justify-between gap-2"><b className="text-sm">自动维护与阈值</b>{state(vacuumKnown?!vacuumOff:null,'开启','已关闭 / 需评估')}</div><div className="overflow-auto"><table><thead><tr><th>表级参数</th><th>实际值 / 来源</th><th>原脚本候选</th></tr></thead><tbody><tr><td>vacuum_scale_factor</td><td>{scale.value} · {scale.source}</td><td>0.02 <span className="text-xs text-muted">{scale.value==='未知'?'待检测':Number(scale.value)===0.02?'· 一致':'· 不同'}</span></td></tr><tr><td>analyze_scale_factor</td><td>{analyzeScale.value} · {analyzeScale.source}</td><td>0.01 <span className="text-xs text-muted">{analyzeScale.value==='未知'?'待检测':Number(analyzeScale.value)===0.01?'· 一致':'· 不同'}</span></td></tr></tbody></table></div><p className="text-xs text-muted">候选不等于已批准目标；不要仅因不等于候选值判定需要修改。</p></div>
   </div></Panel>
   <Panel title="离线专项脚本检修前检查" extra={<Badge tone="warn">仅供人工确认</Badge>}><div className="space-y-3 p-5">
    <div className="grid gap-2 sm:grid-cols-2 text-sm">
     <div className="flex justify-between gap-2 rounded border border-line p-3">分析站同步已暂停且无断点 {state(sync?!!paused:null)}</div>
     <div className="flex justify-between gap-2 rounded border border-line p-3">目标 PG 非恢复模式 {state(identity? !identity.in_recovery:null)}</div>
     <div className="flex justify-between gap-2 rounded border border-line p-3">其他客户端事务可见性 {state(activity?.full_visibility,'完整','权限不足')}</div>
     <div className="flex justify-between gap-2 rounded border border-line p-3">当前活动事务与维护锁 {state(blocked?false:quiet?true:null,'本次观测未发现','发现活动 / 冲突')}</div>
     <div className="flex justify-between gap-2 rounded border border-line p-3">New API 业务、写入任务停服 <Badge>人工确认</Badge></div>
     <div className="flex justify-between gap-2 rounded border border-line p-3">备份可恢复、磁盘和 WAL 余量 <Badge>人工确认</Badge></div>
    </div>
    <p className="text-xs leading-5 text-amber-800">即使本次观测无活动事务，也不能证明业务已停服。本诊断页不会写 PG 或停服；在线维护 TAB 在部署方开启后提供白名单操作，不要求业务停服；此处仅是外部停服脚本的检查项。执行前必须重新检查真实目标、备份和维护窗口。</p>
    <div className="grid gap-2 sm:grid-cols-3 text-xs text-muted"><span>活动：{num(activity?.active_clients)}</span><span>未结束事务：{num(activity?.open_transactions)}</span><span>idle in transaction：{num(activity?.idle_in_transaction)}</span><span>活跃 autovacuum：{num(activity?.active_autovacuum)}</span><span>logs 冲突锁：{num(activity?.logs_conflicting_locks)}</span><span>logs 正在 VACUUM：{truth(activity?.logs_vacuum_running,'是','否')}</span></div>
   </div></Panel>
   <Panel title="维护方案 · 复制到独立管理员会话"><div className="space-y-3 p-5">
    <Command title="只读预检 SQL" text={checkSQL} desc="用于补充核验；普通只读账号看不到完整活动状态时，不得认为计数为 0。" Btn={Btn} toast={toast}/>
    <Command title="推荐执行入口：已验证专项脚本" text={verifiedScript} desc="先按此命令只读预检；确认正确 context、节点、备份及业务停服后，才追加 --apply --confirm-stopped 并交互确认。VACUUM / ANALYZE 按原脚本的门禁执行。" Btn={Btn} toast={toast}/>
    <Command title="普通 VACUUM SQL（已验证措施）" text={vacuumSQL} desc="独立 psql 会话执行，禁止 VACUUM FULL、并行及尾页截断。成本节流并非物理 I/O 限制；超时或停止后核查实际状态，不自动继续。" Btn={Btn} toast={toast}/>
    <Command title="定向 ANALYZE SQL（已验证措施）" text={analyzeSQL} desc="仅 public.logs(request_id)，更新后检查列统计和执行计划；统计变化不能事务回退到维护前。" Btn={Btn} toast={toast}/>
    <Command title="logs 自动维护阈值（候选，需验证）" text={thresholdSQL} desc="仅生成 SQL；由 PG 管理员在已核验目标库、停服审批后人工执行。先保存当前 reloptions 与下方回退脚本。不修改全局参数，也不需要重启 PG。不是本轮已实测收益措施。" Btn={Btn} toast={toast}/>
    {rollbackSQL?<Command title="按当前表级配置生成回退 SQL" text={rollbackSQL} desc="基于本次诊断快照：显式设置恢复原值，原来继承全局的恢复 RESET。执行候选变更之前先复制保存；刷新诊断后会重新生成，不能把修改后的配置当作旧值。" Btn={Btn} toast={toast}/>:<p className="text-xs text-amber-800">尚未获得可安全生成回退 SQL 的表级设置；请在 PG 管理终端核对并记录 reloptions，不要直接应用候选值。</p>}
   </div></Panel>
  </>}
  {tab==='params'&&<Panel title="PostgreSQL 参数实际状态"><div className="space-y-3 p-5"><p className="text-xs leading-5 text-muted">显示当前只读诊断会话的 pg_settings 值与来源。角色、数据库、客户端会话覆盖可导致它与业务连接不同；当前 PG 容器内存、CPU 和业务连接池未通过 K8s 读取。pending_restart 为 PG 报告的重启待生效标记，不代表所有未来变更的状态。</p><div className="overflow-auto"><table><thead><tr><th>参数</th><th>实际值</th><th>来源 / context</th><th>修改生效方式</th><th>待重启</th><th>评估依据</th></tr></thead><tbody>{settings.map(s=><tr key={s.name}><td className="font-mono text-xs">{s.name}</td><td>{displaySetting(s)}</td><td>{s.source}<div className="text-xs text-muted">{s.context}</div></td><td className="text-xs">{({postmaster:'重启 PG',sighup:'重载 PG 配置',backend:'新连接',superuser_backend:'新连接（特权）',superuser:'会话 / 重载（特权）',user:'会话 / 重载',internal:'内部参数，不可修改'} as Record<string,string>)[s.context]||'需核实'}</td><td>{s.pending_restart?<Badge tone="warn">是</Badge>:'否'}</td><td className="min-w-[210px] text-xs text-muted">{notes[s.name]||'采集观察；调整前需结合真实负载和资源评估。'}{s.min!=null&&s.max!=null&&<div className="mt-1">PG 合法范围：{s.min} — {s.max} {s.unit||''}</div>}</td></tr>)}</tbody></table></div>{!settings.length&&<p className="text-sm text-muted">{busy?'正在读取…':'当前未获得参数，不能判断是否调整到位。'}</p>}<p className="text-xs text-muted">全局调参默认只建议检查，不生成未经验证的固定 ALTER SYSTEM 值；容器启动参数和 ConfigMap 管理方式需先由管理员确认。</p></div></Panel>}
  {tab==='index'&&<Panel title="实际索引目录与诊断"><div className="space-y-3 p-5">
   <div className="grid gap-3 md:grid-cols-2"><div className="rounded border border-line p-3 text-sm">logs(request_id) 有效 B-tree 前缀 <div className="mt-2">{state(requestIndex,'存在','未发现')}</div></div><div className="rounded border border-line p-3 text-sm">tasks(updated_at, id) 有效 B-tree 前缀 <div className="mt-2">{state(taskIndex,'存在','未发现')}</div></div><div className="rounded border border-line p-3 text-sm md:col-span-2">logs(created_at, id) 历史导入分页有效完整 B-tree 前缀<div className="mt-2">{state(pagingIndex,'存在','未发现')}</div><p className="mt-2 text-xs text-muted">列顺序必须为 created_at、id；(id, created_at) 不能等价替代。部分索引需另核对谓词及执行计划。</p>{pagingIndex===false&&<div className="mt-3 space-y-2"><p className="text-xs text-amber-800">未发现匹配的完整索引，建议 DBA 先检查现有部分索引及实际执行计划，再评估以下 DDL。不要直接删除旧索引；创建过程会消耗 PG I/O 和空间，本页不执行 DDL。</p><code className="block whitespace-pre-wrap break-all rounded bg-slate-100 p-2 text-xs">CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_created_at_id ON public.logs (created_at, id);</code></div>}</div></div>
   <p className="text-xs leading-5 text-muted">检查有效、非部分 B-tree 的前导键，不以索引名称判定，也不将缺失候选索引直接当成缺陷。特别是任务更新追平的查询计划，需镜像实测后决定是否建索引。</p>
   <div className="overflow-auto"><table><thead><tr><th>表 / 索引</th><th>键与类型</th><th>有效</th><th>扫描次数</th><th>大小</th></tr></thead><tbody>{(indexes?.items||[]).map(i=><tr key={i.table+'/'+i.name}><td><div>{i.table}</div><code className="text-xs">{i.name}</code></td><td>{i.keys?.join(', ')||'未知'}<div className="text-xs text-muted">{i.method}{i.partial?' · 部分索引':''}</div></td><td>{state(i.valid,'有效','无效')}</td><td>{num(i.scans)}</td><td>{size(i.size_bytes)}</td></tr>)}</tbody></table></div>
   <p className="text-xs text-muted">已读取 {indexes?indexes.items.length:'未知'} / {indexes?.total??'未知'} 个索引，最多 200 项。统计为累计观测值，不能单凭 idx_scan 判断索引可删除。</p>
   <div className="rounded border border-line p-3 text-sm"><b>pg_stat_statements</b><p className="mt-1 text-xs text-muted">扩展目录：{truth(identity?.pg_stat_statements_installed,'已安装','未安装')}；预加载参数：{settings.find(s=>s.name==='shared_preload_libraries')?.value||'未配置 / 未知'}。未读取实际 Top SQL 文本，不判定扩展运行情况。</p></div>
  </div></Panel>}
  {tab==='execute'&&<PGMaintenancePanel status={status} report={report} api={api} reload={reload} refreshHealth={refresh} healthRefreshing={busy} onOpenRuntime={onOpenRuntime} Panel={Panel} Btn={Btn} Badge={Badge} Modal={Modal} toast={toast}/>}
  {tab==='deploy'&&<Panel title="New API / K3s 部署层检查"><div className="space-y-3 p-5">
   <p className="rounded bg-amber-50 p-3 text-xs leading-5 text-amber-900">PG SQL 不能可靠读取 New API 进程的连接池、PG 容器 /dev/shm 或其 CPU/内存限制。当前分析站没有 K3s 权限，因此这些项标记为未检测，而不是编造实际值。</p>
   <div className="overflow-auto"><table><thead><tr><th>检查项</th><th>实际状态</th><th>原脚本建议</th></tr></thead><tbody><tr><td>SQL_MAX_OPEN_CONNS / SQL_MAX_IDLE_CONNS</td><td>需 Kuboard 核对</td><td>30 / 10（候选）</td></tr><tr><td>PG /dev/shm</td><td>需宿主或容器核对</td><td>1Gi（候选）</td></tr><tr><td>PG 容器 CPU、内存</td><td>需 Kuboard 核对</td><td>按实际 PG 压测评估</td></tr></tbody></table></div>
   <Command title="外部只读检测命令" text={deploymentChecks} desc="仅显示资源与明确允许的非敏感环境变量。需要实际集群权限；不要在错误集群执行。" Btn={Btn} toast={toast}/>
   <Command title="Kuboard · New API 连接池 env 片段" text={poolYAML} desc="候选建议，不是完整 Deployment。合并到目标容器，备份旧配置，需滚动更新。" Btn={Btn} toast={toast}/>
   <Command title="Kuboard · PostgreSQL /dev/shm 片段" text={shmYAML} desc="候选建议，不是完整 Deployment；需重启 PG，且 tmpfs 占用受容器内存约束。仅在实际需要、备份和停服确认后合并。" Btn={Btn} toast={toast}/>
  </div></Panel>}
 </div>
}
