import {useEmbedLifecycle,embedActiveNow,managedEmbed,announceEmbedReady,announceEmbedFailure} from './embedLifecycle'
import {ConfirmProvider,useConfirm,lockDialogScroll} from './ConfirmDialog'
import React, {useEffect,useRef,useState,useContext} from 'react'
import {createRoot} from 'react-dom/client'
import {createPortal} from 'react-dom'
import './style.css'
import LogDetail from './LogDetail'
import LogTable,{copyLogText} from './LogTable'
import RankTable from './RankTable'
import BulkImportPanel from './BulkImportPanel'
import FilterCombobox from './FilterCombobox'
import RuntimeConfigCenter from './RuntimeConfigCenter'
import TrafficTrend from './TrafficTrend'
import PGHealthCenter from './PGHealthCenter'
import ErrorAttributionCenter from './ErrorAttributionCenter'
import RestorePanel from './RestorePanel'
import BackupTaskPanel,{backupTaskErrors,useBackupTask} from './BackupTaskPanel'
import QueryMaintenance,{JobProgress,waitForQueryJob,queryJobErrors} from './QueryMaintenance'
import DataConsistencyPanel from './DataConsistencyPanel'
import BillExportPanel from './BillExportPanel'
import LogExportPanel from './LogExportPanel'
import CustomerAPICenter from './CustomerAPICenter'
import ResourceDiagnostics,{formatBytes,formatCPUQuota} from './ResourceDiagnostics'
import CatchupTuning from './CatchupTuning'
import DateRangePicker,{presetRange,parseShanghaiRange} from './DateRangePicker'
import {CurrencyContext,quotaCny} from './currency'
import {useNarrowLayout} from './useNarrowLayout'
import {automaticRefreshDue,bulkImportActive} from './refresh-policy.mjs'

const PREFIX='/api/analytics/v1'
type Obj=Record<string,any>
type IconName='overview'|'logs'|'rank'|'sync'|'snapshot'|'settings'|'logout'|'refresh'|'search'|'menu'|'close'|'download'|'arrow'|'check'|'clock'|'alert'|'database'|'chevron'|'copy'|'shield'
const icons:Record<IconName,React.ReactNode>={
 overview:<><rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/></>,
 logs:<><path d="M5 3h11l4 4v14H5z"/><path d="M15 3v5h5M8 12h9M8 16h9"/></>,
 rank:<><path d="M4 20V10h4v10M10 20V4h4v16M16 20v-7h4v7M2 20h20"/></>,
 sync:<><path d="M20 7a9 9 0 0 0-15-2L2 8m0-5v5h5M4 17a9 9 0 0 0 15 2l3-3m0 5v-5h-5"/></>,
 snapshot:<><path d="m12 3 10 5-10 5L2 8zm-10 9 10 5 10-5M2 16l10 5 10-5"/></>,
 settings:<><circle cx="12" cy="12" r="3"/><path d="m9 3-.5 2.5-2 .9L4 5l-2 3.5 2 1.8v2.4l-2 1.8L4 18l2.5-1.4 2 .9L9 20h4l.5-2.5 2-.9L18 18l2-3.5-2-1.8v-2.4l2-1.8L18 5l-2.5 1.4-2-.9L13 3z"/></>,
 logout:<><path d="M11 4H4v16h7m4-12 4 4-4 4m-6-4h10"/></>,
 refresh:<><path d="M20 11a8 8 0 1 0-2 6m2-12v6h-6"/></>,
 search:<><circle cx="10" cy="10" r="6"/><path d="m15 15 5 5"/></>,
 menu:<path d="M4 6h16M4 12h16M4 18h16"/>,
 close:<path d="m6 6 12 12M18 6 6 18"/>,
 download:<><path d="M12 3v12m-4-4 4 4 4-4M4 16v5h16v-5"/></>,
 arrow:<path d="M5 12h14m-6-6 6 6-6 6"/>,
 check:<path d="m5 12 4 4L19 6"/>,
 clock:<><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></>,
 alert:<><path d="m12 3 10 18H2zM12 9v4m0 4v.1"/></>,
 database:<><ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 4 16 4 16 0V5M4 12c0 4 16 4 16 0"/></>,
 chevron:<path d="m9 6 6 6-6 6"/>,
 copy:<><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V4H4v12h4"/></>,
 shield:<><path d="m12 3 8 3v6c0 5-4 8-8 10-4-2-8-5-8-10V6z"/><path d="m8 12 3 3 5-6"/></>
}
function Icon({name,size=18}:{name:IconName,size?:number}){return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">{icons[name]}</svg>}
const pretty=(v:any)=>v===null||v===undefined?'—':typeof v==='number'?v.toLocaleString('zh-CN',{maximumFractionDigits:3}):typeof v==='boolean'?(v?'是':'否'):String(v)
const compact=(v:any)=>v===null||v===undefined?'—':new Intl.NumberFormat('en',{notation:'compact',maximumFractionDigits:2}).format(Number(v))
const date=(s:any)=>s>0?new Date(s*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const typeName:Obj={1:'充值',2:'消费',3:'管理',4:'系统',5:'错误',6:'退款'}
const catName:Obj={common:'使用日志',login:'登录日志',drawing:'绘图日志',task:'任务日志'}
const rankName:Obj={user:'用户',token:'令牌',group:'分组',model:'模型',channel:'渠道','token-model':'模型明细'}
const labels:Obj={performance:'用时 / 首字',id:'ID',created_at:'时间',submit_time:'提交时间',updated_at:'更新时间',site:'站点',source_id:'源事件ID',username:'用户',user_id:'用户ID',token_name:'令牌',token_id:'令牌ID',group_name:'分组',model_name:'模型',channel_id:'渠道ID',channel_name:'渠道',type:'类型',quota:'消耗金额（人民币）',original_quota:'原价金额（人民币）',prompt_tokens:'输入 Token',completion_tokens:'输出 Token',cache_tokens:'缓存命中',cache_creation_tokens:'缓存创建',use_time:'用时(s)',avg_use_time:'平均用时(s)',frt_ms:'首字(ms)',is_stream:'流式',stream_error:'流异常',ip:'IP',user_agent:'User-Agent (UA)',client_name:'客户端',client_version:'客户端版本',sdk_version:'SDK 版本',usage_backfill_status:'用量回查状态',error_type:'错误类型',error_code:'错误代码',request_id:'Request ID',upstream_request_id:'上游 Request ID',login_method:'登录方式',mj_id:'绘图ID',task_id:'任务ID',platform:'平台',status:'状态',action:'操作',status_code:'错误码',request_count:'请求数',error_count:'失败请求',error_rate:'错误率',retry_success_count:'重试成功',retry_failed_count:'重试失败',direct_error_count:'直接错误',error_attempt_count:'错误尝试',success_count:'成功次数',count:'数量'}
const errorNames:Obj={SYNC_INTENT_WRITE_FAILED:'同步启停状态未能持久化，请检查数据卷权限及空间；本进程已暂停普通同步',RESOURCE_MEMORY_PRESSURE:'容器内存压力过高，已推迟计算，请稍后重试',WARM_TARGET_COOLDOWN:'上次异常中断的预热目标正在冷却',LOGIN_REQUIRED:'登录已失效，请重新登录',INVALID_CREDENTIAL:'密码错误',LOGIN_RATE_LIMIT:'登录尝试过多，请稍后再试',SNAPSHOT_NOT_READY:'首次同步尚未完成，请前往同步管理查看进度',WINDOW_NOT_COVERED:'所选时间不在已导入数据范围内',QUERY_EXPIRED:'查询上下文已过期，请刷新',SNAPSHOT_EXPIRED:'快照已过期，请刷新查询',QUERY_FAILED_OR_BUDGET_EXCEEDED:'查询失败或超过资源预算，请缩短时间范围后重试',BILL_SUBJECT_REQUIRED:'请选择用户、令牌或渠道',DISK_LOW:'磁盘剩余空间不足，请清理或扩容后重试',EXPORT_FAILED:'导出文件生成失败',EXPORT_BUDGET_OR_QUERY_FAILED:'导出失败，请检查时间范围、磁盘剩余空间或服务状态后重试',PAUSE_SYNC_AND_WAIT_FIRST:'请先暂停同步并等待当前轮次结束',CATCHUP_AUTO_RESUME_ACTIVE:'追平已启用自动恢复；请停止后续跑并关闭自动恢复，或等待完成后再暂停',MEMORY_BUDGET_REQUIRES_RESTART:'内存预算修改需重启服务',DEMO_HAS_NO_PG_SYNC:'演示模式没有 PG 同步',SNAPSHOT_VERIFICATION_FAILED:'快照校验失败，请检查服务日志'}
Object.assign(errorNames,{STORAGE_GC_ADMIN_REQUIRED:'仅独立分析站管理员可管理快照空间',STORAGE_GC_MIRROR_ONLY:'镜像模式才支持快照回收',STORAGE_GC_DISABLED:'快照回收已关闭',STORAGE_GC_PREVIEW_ONLY:'当前只读检测模式；请完成验收后在系统设置开启手动或自动回收',STORAGE_GC_PLAN_CHANGED:'回收预览已变化，请重新检测',STORAGE_GC_BUSY:'快照回收任务正在运行',STORAGE_GC_JOB_CHANGED:'批量回收任务已结束或发生变化，请刷新状态',INVALID_STORAGE_GC_REQUEST:'无效的快照回收操作'})
Object.assign(errorNames,backupTaskErrors,{BACKUP_NOT_CONFIGURED:'尚未配置备份目标，请先设置本地目录或 S3 兼容存储',SYNC_BUSY:'有同步任务正在执行，请等待结束',BULK_IMPORT_ACTIVE:'历史导入尚未结束，请先停止或等待完成',INVALID_BULK_DATE_RANGE:'日期格式或范围无效（最多365天）',INVALID_SOURCE_TIMEOUT:'PG 单条语句超时必须为 5–120 秒的整数',INVALID_BULK_BATCH_SIZE:'批次必须为1至10000的整数',BULK_JOB_NOT_ACTIVE:'该任务已结束或已切换，请刷新状态',BULK_IMPORT_START_FAILED:'无法启动历史导入，请检查服务状态',INVALID_BULK_IMPORT:'无效的历史导入请求',UNSAFE_ENGINE_BUDGET:'资源配置超出容器安全预算，请检查实际内存/CPU限制',BULK_CHECKPOINT_CHANGED:'断点已失效或被其他任务替换，请刷新状态',USE_BULK_START_FOR_OPTIONS:'请使用后台任务接口指定资源预算或恢复断点',SPILL_DISK_LOW:'磁盘剩余空间不足，请先扩容或安全清理旧数据'})
Object.assign(errorNames,{BILL_BUSY:'已有账单或预览任务占用资源，请稍后重试',BILL_PREFLIGHT_STALE:'预览已过期、条件或汇率变化，请重新在线预览',INVALID_BILL:'账期、客户或金额范围无效',BILL_FUTURE_PERIOD:'账期开始日期不能晚于当前时间',BILL_UNAVAILABLE:'账单不可用，请检查覆盖范围或缩短账期',BILL_NOT_FOUND:'未找到该账单记录',BILL_NOT_READY:'账单尚未生成完成',BILL_ARTIFACT_NOT_FOUND:'账单文件不存在或已过期',EMBED_READ_ONLY:'当前会话无此操作权限，请联系管理员'},queryJobErrors,{PG_HEALTH_MIRROR_ONLY:'演示模式没有真实 PG 数据源',PG_HEALTH_CHECK_RUNNING:'已有 PG 检测正在运行，请稍后刷新',PG_HEALTH_ADMIN_REQUIRED:'PG 检测仅限独立管理员会话',PG_MAINTENANCE_DISABLED:'PG 维护执行未开启，需在部署配置设置 ANALYTICS_PG_MAINTENANCE_ENABLED=1 并重启',PG_MAINTENANCE_ACTIVE:'PG 维护任务执行中，请等待结束后再操作',PG_MAINTENANCE_SOURCE_CHANGED:'目标 PG 或数据来源身份变化，已拒绝操作',PG_MAINTENANCE_MULTIPLE_TARGETS:'多主机 PG DSN 不支持在线维护，请使用原脚本',PG_MAINTENANCE_JOB_CHANGED:'维护任务状态已变化，请刷新',PG_MAINTENANCE_AUDIT_FAILED:'维护审计无法写入，请检查配置卷后重启 analytics-site',INVALID_PG_MAINTENANCE_REQUEST:'维护操作确认不完整或参数无效',CATCHUP_NOT_NEEDED:'当前水位无需快速追平，或尚无完整快照',INVALID_CATCHUP_RATE:'追平限速必须为1至16 MB/s',CLOUD_BACKUP_LIST_FAILED:'云端备份列表读取失败，请检查 Bucket、Prefix、地域、签名及权限',BACKUP_RESTORE_FAILED:'恢复失败，未启用暂存目录',RESTORE_ACTIVATION_DISABLED:'未配置受控恢复目录',RESTORE_ACTIVATION_FAILED:'无法安排启用，请重新核对来源和暂存快照',RESTORE_RESTART_REQUIRED:'已有待启用目录，请先重启分析站或离线回退启用记录'})
Object.assign(errorNames,{LOG_EXPORT_BUSY:'已有日志导出任务运行中，请在任务列表查看',LOG_EXPORT_STORAGE_LIMIT:'导出存储预算不足或任务记录已满，请删除旧文件或清理磁盘',LOG_EXPORT_NOT_FOUND:'导出记录不存在或已清理',LOG_EXPORT_NOT_ACTIVE:'任务已结束或文件已过期，请刷新',LOG_EXPORT_JOURNAL_FAILED:'导出记录无法可靠保存，请检查数据卷后重启',INVALID_LOG_EXPORT:'导出范围无效，请重新查询使用日志'})
class ApiError extends Error{status:number;code:string;constructor(status:number,msg:string){super(errorNames[msg]||msg);this.status=status;this.code=msg}}
let embedSessionToken=''
function embedHeaders():Record<string,string>{
 return embedded?{'X-Analytics-Embed':'1','X-Analytics-Embed-Frame':embedParams.get('frame')||'','X-Analytics-Embed-Session':embedSessionToken}:{}
}
async function api(path:string,opts:RequestInit={}):Promise<any>{
 // Keep admissions already in flight readable so a late waiter can be
 // released. Hidden frames may exchange/validate or release, not start work.
 if(managedEmbed&&!embedActiveNow()&&path!=='/embed/session'&&path!=='/me'&&!/^\/query-jobs\/[^/]+\/release$/.test(path))throw new DOMException('Aborted','AbortError')
 const res=await fetch(PREFIX+path,{...opts,credentials:embedded?'omit':'same-origin',headers:{'Content-Type':'application/json','X-Analytics-Action':'1',...opts.headers,...embedHeaders()}})
 if(!res.ok){if(res.status===401&&embedded&&embedSessionToken)announceEmbedFailure();let message='HTTP '+res.status;try{const v=await res.json();message=v.reason||v.error||message}catch{}throw new ApiError(res.status,message)}
 return res.json()
}
const post=(path:string,body:Obj)=>api(path,{method:'POST',body:JSON.stringify(body)})
function Btn({children,onClick,primary=false,disabled=false,icon,type='button',danger=false}:any){
 return <button type={type} disabled={disabled} onClick={onClick} className={'inline-flex items-center justify-center gap-2 rounded-lg px-3.5 py-2 text-sm font-medium transition '+(danger?'border border-red-200 text-red-700 bg-red-50 hover:bg-red-100':primary?'bg-accent text-white hover:bg-[#09574f]':'border border-line bg-white text-ink hover:bg-slate-50')}>{icon&&<Icon name={icon} size={16}/>} {children}</button>
}
function Panel({children,className='',title,extra}:any){return <section className={'analytics-panel rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610] '+className}>{(title||extra)&&<header className="analytics-panel-header flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-4"><h3 className="font-semibold text-[15px]">{title}</h3>{extra}</header>}{children}</section>}
function Empty({text='暂无数据'}:{text?:string}){return <div className="px-5 py-14 text-center text-muted"><div className="mx-auto mb-3 flex size-11 items-center justify-center rounded-xl bg-slate-100"><Icon name="database" size={22}/></div>{text}</div>}
function ErrorBanner({message,onClose}:any){return message?<div role="alert" className="flex items-start gap-3 rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-800"><Icon name="alert"/><span className="flex-1 break-words">{message}</span>{onClose&&<button aria-label="关闭错误" onClick={onClose}><Icon name="close"/></button>}</div>:null}
function Loading(){return <div role="status" className="flex items-center gap-2 py-8 justify-center text-muted"><span className="size-4 animate-spin rounded-full border-2 border-slate-300 border-t-accent"/>正在查询快照…</div>}
function Badge({children,tone='neutral'}:any){return <span className={'inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium '+(tone==='good'?'bg-emerald-50 text-emerald-700':tone==='warn'?'bg-amber-50 text-amber-700':tone==='bad'?'bg-rose-50 text-rose-700':'bg-slate-100 text-slate-600')}>{children}</span>}
function Input({label,value,onChange,type='text',placeholder='',min,max,step,disabled=false}:any){return <label className="flex min-w-0 flex-col gap-1.5"><span className="text-xs font-medium text-muted">{label}</span><input className="w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm" type={type} value={value??''} onChange={e=>onChange(e.target.value)} placeholder={placeholder} min={min} max={max} step={step} disabled={disabled}/></label>}
function Select({label,value,onChange,options}:any){return <label className="flex min-w-0 flex-col gap-1.5"><span className="text-xs font-medium text-muted">{label}</span><select className="rounded-lg border border-line bg-white px-3 py-2.5 text-sm" value={value} onChange={e=>onChange(e.target.value)}>{options.map(([k,v]:any)=><option key={k} value={k}>{v}</option>)}</select></label>}
function displayCell(k:string,v:any,currency:any){if(k==='quota'||k==='original_quota')return quotaCny(v,currency);if(['created_at','submit_time','updated_at'].includes(k))return date(v);if(k==='type')return <Badge tone={v===5?'bad':v===2?'good':'neutral'}>{typeName[v]||v}</Badge>;if(k==='error_rate')return Number.isFinite(Number(v))?(Number(v)*100).toFixed(2)+'%':'—';if(k==='stream_error')return v===true?<Badge tone="bad">异常</Badge>:pretty(v);return pretty(v)}
function DataTable({rows=[],columns=[],onRow,actionLabel='详情',action}:any){
 const currency=useContext(CurrencyContext)
 if(!rows.length)return <Empty/>
 return <div className="scrollbar overflow-x-auto"><table><thead><tr>{columns.map((k:string)=><th key={k}>{labels[k]||k}</th>)}{(onRow||action)&&<th className="sticky right-0 bg-slate-50">操作</th>}</tr></thead><tbody>{rows.map((r:Obj,i:number)=><tr key={String(r.site||'')+':'+String(r.source_id||r.id||i)+':'+i}>{columns.map((k:string)=><td key={k} className="num max-w-[240px] truncate" title={k==='quota'||k==='original_quota'?quotaCny(r[k],currency):String(r[k]??'')}>{displayCell(k,r[k],currency)}</td>)}{(onRow||action)&&<td className="sticky right-0 bg-white"><button className="font-medium text-accent hover:underline" onClick={()=>onRow?onRow(r):action(r)}>{actionLabel}</button></td>}</tr>)}</tbody></table></div>
}
function Modal({title,children,onClose,wide=false}:any){
 const panel=useRef<HTMLElement|null>(null),closeRef=useRef<HTMLButtonElement|null>(null),onCloseRef=useRef(onClose)
 onCloseRef.current=onClose
 useEffect(()=>{
  const previous=document.activeElement as HTMLElement|null,unlockScroll=lockDialogScroll()
  closeRef.current?.focus({preventScroll:true})
  const fn=(e:KeyboardEvent)=>{
   // The top-layer confirmation owns keyboard navigation and Escape.
   if(document.querySelector('dialog[data-analytics-confirm][open]'))return
   if(e.key==='Escape'){e.preventDefault();onCloseRef.current();return}
   if(e.key!=='Tab'||!panel.current)return
   const focusable=Array.from(panel.current.querySelectorAll<HTMLElement>('button:not([disabled]),a[href],input:not([disabled]),select:not([disabled]),textarea:not([disabled]),summary,[tabindex="0"]')).filter(el=>el.getClientRects().length>0)
   if(!focusable.length)return
   const first=focusable[0],last=focusable[focusable.length-1]
   if(e.shiftKey&&(document.activeElement===first||!panel.current.contains(document.activeElement))){e.preventDefault();last.focus()}
   else if(!e.shiftKey&&(document.activeElement===last||!panel.current.contains(document.activeElement))){e.preventDefault();first.focus()}
  }
  document.addEventListener('keydown',fn)
  return()=>{document.removeEventListener('keydown',fn);unlockScroll();if(previous?.isConnected&&!document.querySelector('dialog[data-analytics-confirm][open]'))previous.focus({preventScroll:true})}
 },[])
 return createPortal(<div className="analytics-modal-overlay fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-2 sm:p-4" onMouseDown={e=>{if(e.target===e.currentTarget)onClose()}}><section ref={panel} role="dialog" aria-modal="true" aria-label={title} className={'analytics-modal-panel flex max-h-[calc(100dvh-16px)] w-full flex-col overflow-hidden rounded-xl bg-white shadow-2xl sm:max-h-[90dvh] '+(wide==='rank'?'max-w-[min(96vw,1500px)]':wide?'max-w-[1000px]':'max-w-4xl')}><header className="analytics-modal-header shrink-0 flex items-center justify-between border-b border-line px-4 py-3 sm:px-6"><h3 className="min-w-0 break-words font-semibold text-lg">{title}</h3><button type="button" ref={closeRef} aria-label="关闭" onClick={onClose} className="analytics-modal-close shrink-0 rounded p-2 hover:bg-slate-100"><Icon name="close"/><span className="analytics-modal-close-text">关闭</span></button></header><div className="analytics-modal-body min-h-0 overflow-auto overscroll-contain p-4 sm:p-6" data-testid="analytics-modal-body">{children}</div></section></div>,document.body)
}

function Login({onLogin}:any){
 const [password,setPassword]=useState(''),[err,setErr]=useState(''),[busy,setBusy]=useState(false)
 return <div className="min-h-screen bg-shell flex items-center justify-center p-5"><div className="w-full max-w-[430px]"><div className="mb-8 flex items-center gap-3 text-white"><div className="rounded-xl bg-teal-500 p-3"><Icon name="rank" size={25}/></div><div><div className="text-xl font-semibold tracking-tight">Analytics Site</div><p className="mt-1 text-xs text-slate-400">NEW API · 独立日志与分析中心</p></div></div><form className="space-y-5 rounded-2xl bg-white p-7 shadow-2xl" onSubmit={async e=>{e.preventDefault();setErr('');setBusy(true);try{await post('/login',{password});onLogin()}catch(e:any){setErr(e.message)}finally{setBusy(false)}}}><h1 className="text-2xl font-semibold">管理员登录</h1><p className="text-sm leading-relaxed text-muted">仅用于授权镜像站及隔离测试。分析数据与业务请求链路分离。</p><ErrorBanner message={err}/><Input label="管理员密码" type="password" value={password} onChange={setPassword} placeholder="输入部署时配置的密码"/><div className="pt-1"><button disabled={busy||!password} className="w-full rounded-lg bg-accent px-4 py-3 font-medium text-white">{busy?'登录中…':'登录分析中心'}</button></div><div className="flex items-center gap-2 text-xs text-muted"><Icon name="shield" size={15}/> 会话由服务端验证</div></form><p className="mt-5 text-center text-xs text-slate-400">Go · DuckDB · Parquet · Redis</p></div></div>
}
const nav=[['overview','经营总览','overview'],['logs','日志查询','logs'],['rank','分类排行','rank'],['bills','账单中心','database'],['error-governance','错误归因','alert'],['customer-api','API 服务','database'],['sync','数据源与同步','sync'],['resources','资源与 I/O','database'],['snapshot','快照管理','snapshot'],['backup','备份管理','database'],['preaggregates','预聚合与缓存','database'],['settings','系统设置','settings']] as const
const pageTitles:Obj={overview:['经营总览','统一快照下的用量、质量和性能分析'],logs:['日志查询','四类日志独立查询、详情及导出'],rank:['分类排行','五个统计维度，共享同一查询窗口'],bills:['账单中心','基于固定分析快照异步生成消费账单'],'customer-api':['API 服务','对客兼容接口文档、运行指标和同源调试'],sync:['数据源与同步','单 PostgreSQL 只读同步、游标和数据覆盖'],resources:['资源与 I/O','容器内存、DuckDB、Redis、磁盘 I/O 与异常重启诊断'],'error-overview':['错误概览','错误码分布、趋势及来源下钻'],'error-governance':['错误归因','错误码分布、指纹分析、趋势告警与安全清理'],snapshot:['快照管理','不可变 Parquet 版本、校验和回退'],backup:['备份管理','压缩、校验并导出已发布快照，安全导入归档'],preaggregates:['预聚合与缓存','检查日级状态、补建历史预聚合及热点查询缓存'],settings:['系统设置','后台可调刷新周期及资源预算']}
const commonFilters=[['username','用户名'],['token_name','令牌名'],['model_name','模型名'],['group_name','分组'],['channel_id','渠道'],['request_id','Request ID'],['upstream_request_id','上游 Request ID'],['ip','IP 地址']]
const catFilters:Obj={common:commonFilters,login:[['username','用户名'],['login_method','登录方式'],['ip','IP 地址']],drawing:[['channel_id','渠道'],['mj_id','绘图 ID']],task:[['channel_id','渠道'],['task_id','任务 ID'],['platform','平台'],['status','状态'],['action','操作']]}
const cols:Obj={common:['created_at','channel_id','username','token_name','group_name','type','model_name','performance','prompt_tokens','completion_tokens','quota','ip','request_id','upstream_request_id'],login:['created_at','username','user_id','login_method','ip','site'],drawing:['submit_time','mj_id','user_id','channel_id','action','status','quota'],task:['submit_time','task_id','username','platform','action','status','channel_id','quota','updated_at']}
// Compact default layout; original granular timing/cache/name columns remain
// available. Both request IDs are default, long UA is opt-in.
const availableCols=(category:string)=>[...(cols[category]||[]),...(['common','drawing','task'].includes(category)?['channel_name']:[]),...(['common','login'].includes(category)?['client_name','client_version','sdk_version','user_agent']:[]),...(category==='common'?['cache_tokens','cache_creation_tokens','use_time','frt_ms','is_stream','stream_error','usage_backfill_status','error_type','error_code']:[])]
function QueryBar({category,preset,setPreset,filters,setFilters,start,end,setStart,setEnd,onSubmit,busy,advanced=true,dataAsOf}:any){
 const [expanded,setExpanded]=useState(false)
 const range=preset==='custom'?{start,end}:presetRange(preset,dataAsOf)
 const selected=Object.entries(filters).filter(([k,v])=>v!==''&&v!==null&&v!==undefined&&!(k==='type'&&v==='0')).length
 return <Panel className="analytics-query-bar"><form className="space-y-3 p-3 md:p-4" onSubmit={e=>{e.preventDefault();if(!busy)onSubmit()}}>
  <fieldset disabled={busy} className="space-y-3 min-w-0">
  <div className="analytics-query-controls flex flex-wrap items-end gap-2">
   <div className="analytics-compact-tabs flex flex-wrap gap-1 rounded-lg border border-line bg-slate-50 p-1">{[['today','今天'],['yesterday','昨天'],['7d','近7天'],['30d','近30天'],['60d','近60天']].map(([k,v])=><button type="button" key={k} onClick={()=>setPreset(k)} className={'rounded-md px-2.5 py-2 text-xs font-medium '+(preset===k?'bg-white text-accent shadow-sm ring-1 ring-slate-200':'text-muted hover:text-ink')}>{v}</button>)}</div>
   <DateRangePicker value={range} anchor={dataAsOf} disabled={busy} custom={preset==='custom'} onChange={v=>{setStart(v.start);setEnd(v.end);setPreset('custom')}}/>
   <div className="analytics-query-actions ml-auto flex flex-wrap items-center gap-2">
    {advanced&&<button type="button" aria-expanded={expanded} onClick={()=>setExpanded(v=>!v)} className="rounded-lg border border-line px-3 py-2 text-sm text-muted">{expanded?'收起筛选':'展开筛选'}{selected?' ('+selected+')':''} <span aria-hidden="true">{expanded?'▴':'▾'}</span></button>}
    <Btn onClick={()=>setFilters({})}>清空</Btn><Btn type="submit" primary icon="search" disabled={busy}>查询</Btn>
   </div>
  </div>
  {advanced&&expanded&&<div className="grid grid-cols-2 gap-3 border-t border-line pt-3 sm:grid-cols-3 xl:grid-cols-4">{(catFilters[category]||[]).map(([k,label]:any)=>['group_name','token_name','model_name','channel_id'].includes(k)?<FilterCombobox key={k} field={k} category={category} label={label} idSuggestions={k==='channel_id'} value={filters[k]||''} onChange={(v:string)=>setFilters((old:Obj)=>({...old,[k]:v}))} range={range} api={api}/>:<Input key={k} label={label} value={filters[k]} onChange={(v:string)=>setFilters((old:Obj)=>({...old,[k]:v}))} placeholder={k==='username'?'精确 / %关键词%':'全部'}/>)}{category==='common'&&<><Select label="日志类型" value={filters.type||'0'} onChange={(v:string)=>setFilters((old:Obj)=>({...old,type:v}))} options={[['0','全部'],...Object.entries(typeName)]}/><Select label="流式状态" value={filters.stream_status||''} onChange={(v:string)=>setFilters((old:Obj)=>({...old,stream_status:v}))} options={[['','全部'],['error','流异常']]}/></>}</div>}
 </fieldset></form></Panel>
}
function Metric({label,value,unit,small,accent=false}:any){return <div className="kpi rounded-xl border border-line bg-white p-4 shadow-[0_2px_6px_#132a4609]"><div className="text-xs font-medium text-muted">{label}</div><div className={'num mt-3 text-2xl font-semibold tracking-tight '+(accent?'text-accent':'text-ink')}>{value}<span className="ml-1 text-xs font-normal text-muted">{unit}</span></div>{small&&<div className="mt-2 text-xs text-muted">{small}</div>}</div>}
function Histogram({data=[],labels:ls=[]}:any){const max=Math.max(1,...data);return <div className="analytics-histogram flex items-end justify-between gap-1.5 h-32 pt-4">{data.map((n:number,i:number)=><div className="analytics-histogram-bin flex h-full flex-1 flex-col justify-end items-center gap-1" key={i} title={String(n)}><span className="text-[10px] text-muted num">{compact(n)}</span><div style={{height:Math.max(2,80*n/max)+'px'}} className="analytics-histogram-bar w-full max-w-10 rounded-t bg-teal-600/75"/><span className="text-[10px] text-muted">{ls[i]??i+1}</span></div>)}</div>}
const overviewTabs=[['summary','经营概况'],['traffic','模型调用趋势'],['quality','质量与性能'],['cache','缓存分析']] as const
type OverviewTab=(typeof overviewTabs)[number][0]
function Overview({stats,tab,openError}:any){
 const currency=useContext(CurrencyContext)
 const narrow=useNarrowLayout()
 if(!stats)return <Empty text="选择时间范围后查询统计数据"/>
 if(tab==='summary')return <div className="space-y-4"><div className="grid grid-cols-2 gap-3 lg:grid-cols-3 xl:grid-cols-6"><Metric label="消耗金额（人民币）" value={quotaCny(stats.quota,currency,narrow)} accent/><Metric label="请求总数" value={pretty(stats.total)} small="按请求身份去重"/><Metric label="成功次数" value={pretty(stats.success_count)}/><Metric label="失败请求" value={pretty(stats.failed_count)}/><Metric label="输入 Token" value={compact(stats.prompt_tokens)}/><Metric label="输出 Token" value={compact(stats.completion_tokens)}/></div><p className="text-xs text-muted">统计卡片按现有日志统计规则保留独立过滤口径；Request ID / IP 等明细条件不会自动改变访问统计。逐字段对账尚待完成。</p></div>
 if(tab==='cache')return <div className="space-y-4"><div className="grid grid-cols-2 gap-3 lg:grid-cols-3 xl:grid-cols-5"><Metric label="缓存命中" value={compact(stats.cache_tokens)}/><Metric label="缓存创建" value={compact(stats.cache_creation_tokens)}/><Metric label="综合缓存命中率" value={stats.cache_hit_rate==null?'—':(Number(stats.cache_hit_rate)*100).toFixed(2)+'%'} small={Number(stats.cache_usage_unknown_rows)>0?'存在无法确认协议或用量的消费记录':'按实际总输入加权'}/><Metric label="OpenAI 命中率" value={stats.openai_cache_hit_rate==null?'—':(Number(stats.openai_cache_hit_rate)*100).toFixed(2)+'%'} small="缓存读取 / 输入 Token"/><Metric label="Claude 命中率" value={stats.anthropic_cache_hit_rate==null?'—':(Number(stats.anthropic_cache_hit_rate)*100).toFixed(2)+'%'} small="缓存读取 / (非缓存输入 + 读取 + 创建)"/></div><p className="text-xs text-muted">统计卡片按现有日志统计规则保留独立过滤口径；Request ID / IP 等明细条件不会自动改变访问统计。逐字段对账尚待完成。</p></div>
 return <div className="space-y-4"><div className="grid grid-cols-2 gap-3 lg:grid-cols-3 xl:grid-cols-6"><Metric label="成功次数" value={pretty(stats.success_count)}/><Metric label="失败请求" value={pretty(stats.failed_count)}/><Metric label="RPM" value={pretty(stats.rpm)} small="截至快照最近60秒"/><Metric label="TPM" value={compact(stats.tpm)} small="截至快照最近60秒"/><Metric label="流异常" value={pretty(stats.stream_error_count)}/><Metric label="其他日志" value={pretty(stats.unknown_count)}/></div><div className="grid gap-4 xl:grid-cols-2"><Panel title="请求用时 · 秒"><div className="p-5"><div className="grid grid-cols-3 sm:grid-cols-6 gap-3">{['avg','min','max','p50','p95','p99'].map(k=><div key={k}><div className="text-xs text-muted">{k.toUpperCase()}</div><div className="num mt-1 text-lg font-semibold">{pretty(stats['use_time_'+k])}</div></div>)}</div><Histogram data={stats.use_time_hist} labels={['<1','1–2','2–4','4–8','8–16','16–32','32–64','≥64']}/></div></Panel><Panel title="首字延迟 · 毫秒"><div className="p-5"><div className="grid grid-cols-3 sm:grid-cols-6 gap-3">{['avg','min','max','p50','p95','p99'].map(k=><div key={k}><div className="text-xs text-muted">{k.toUpperCase()}</div><div className="num mt-1 text-lg font-semibold">{pretty(stats['frt_'+k])}</div></div>)}</div><Histogram data={stats.frt_hist} labels={['<100','100','200','500','1k','2k','5k','≥10k']}/></div></Panel></div><Panel title="错误码分布" extra={<Btn onClick={()=>openError('stream_error')}>流异常下钻</Btn>}><div className="p-4 space-y-3">{(stats.error_codes||[]).length?(stats.error_codes||[]).map((r:Obj)=><button key={r.code} className="flex w-full items-center gap-3 rounded-lg border border-line px-4 py-3 text-left hover:bg-slate-50" onClick={()=>openError(String(r.code))}><span className="w-20 font-semibold">HTTP {r.code}</span><span className="flex-1 h-2.5 rounded-full bg-slate-100"><span className="block h-full rounded-full bg-amber-500" style={{width:100*Number(r.count)/Math.max(1,...stats.error_codes.map((x:Obj)=>Number(x.count)))+'%'}}/></span><span className="num">{pretty(r.count)}</span><Icon name="chevron" size={15}/></button>):<Empty text="当前窗口无错误码统计"/>}</div></Panel><p className="text-xs text-muted">统计卡片按现有日志统计规则保留独立过滤口径；Request ID / IP 等明细条件不会自动改变访问统计。逐字段对账尚待完成。</p></div>
}
const shortTabNames:Record<string,string>={'经营概况':'概况','模型调用趋势':'调用趋势','质量与性能':'质量性能','缓存分析':'缓存','使用日志':'使用','登录日志':'登录','绘图日志':'绘图','任务日志':'任务','同步概况':'概况','数据源与水位':'数据源','数据一致性':'一致性','同步记录':'记录'}
function TabText({text,short}: {text:string;short?:string}){return <><span className="analytics-tab-full">{text}</span><span aria-hidden="true" className="analytics-tab-short">{short||shortTabNames[text]||text}</span></>}
function PageTabs<Key extends string>({id,label,tabs,value,onChange}:{id:string;label:string;tabs:readonly (readonly [Key,string])[];value:Key;onChange:(key:Key)=>void}){
 return <div role="tablist" aria-label={label} className="flex flex-wrap gap-1 rounded-lg border border-line bg-white p-1">
  {tabs.map(([key,text],index)=><button key={key} type="button" role="tab" aria-label={text} title={text} id={`${id}-tab-${key}`} aria-controls={`${id}-panel-${key}`} aria-selected={value===key} tabIndex={value===key?0:-1} className={'rounded-md px-4 py-2.5 text-sm font-medium '+(value===key?'bg-accent text-white':'text-muted hover:bg-slate-50')} onClick={()=>onChange(key)} onKeyDown={e=>{
   const count=tabs.length
   const next=e.key==='ArrowRight'?(index+1)%count:e.key==='ArrowLeft'?(index+count-1)%count:e.key==='Home'?0:e.key==='End'?count-1:null
   if(next===null)return
   e.preventDefault()
   const nextKey=tabs[next][0]
   onChange(nextKey)
   document.getElementById(`${id}-tab-${nextKey}`)?.focus()
  }}><TabText text={text}/></button>)}
 </div>
}
const syncTabs=[['overview','同步概况'],['import','历史导入'],['source','数据源与水位'],['consistency','数据一致性'],['history','同步记录']] as const
const syncKinds=['common','login','drawing','task'] as const
function ResourcesPage({status}:any){
 const [restart,setRestart]=useState<Obj|null>(null)
 useEffect(()=>{
  const controller=new AbortController()
  let pending=false
  const refresh=async()=>{if(pending)return;pending=true;try{const data=await api('/admin/resources/restart',{signal:controller.signal});if(!controller.signal.aborted)setRestart(data)}catch{if(!controller.signal.aborted)setRestart({known:false,unavailable:'K3S_POD_STATUS_UNAVAILABLE'})}finally{pending=false}}
  void refresh();const timer=window.setInterval(refresh,15000)
  return()=>{controller.abort();window.clearInterval(timer)}
 },[])
 return <div className="space-y-4" data-testid="resources-page">
   <Panel title="容器实际 I/O（按块设备）">
    <div className="p-4"><dl className="grid grid-cols-2 gap-3 text-sm md:grid-cols-4">{[
     ['CPU 限额',formatCPUQuota(status?.resource?.sample?.cpu_max)],['内存限制',formatBytes(status?.resource?.sample?.memory_max,true)],['内存当前',formatBytes(status?.resource?.sample?.memory_current)],['内存峰值',formatBytes(status?.resource?.sample?.memory_peak)]
    ].map(([label,value])=><div key={label}><dt>{label}</dt><dd className="font-semibold">{value}</dd></div>)}</dl>
     <div className="mt-4 overflow-x-auto"><table><thead><tr><th>设备</th><th>读取 MB/s</th><th>写入 MB/s</th><th>IOPS（合计）</th></tr></thead><tbody>{Object.entries(status?.resource?.rates||{}).map(([device,v]:any)=><tr key={device}><td>{device}</td><td>{(v.read_bytes_per_sec/1e6).toFixed(3)}</td><td>{(v.write_bytes_per_sec/1e6).toFixed(3)}</td><td>{v.combined_iops.toFixed(1)}</td></tr>)}</tbody></table></div>
     <pre className="mt-3 whitespace-pre-wrap break-all text-xs text-muted">{status?.resource?.sample?.io_max||'未发现宿主硬限速配置'}</pre>
     <p className="mt-2 text-xs text-muted">按 cgroup 设备统计整个容器 I/O，设备映射和硬限速需现场验证。</p>
    </div>
   </Panel>
   <Panel title="资源与缓存"><ResourceDiagnostics status={status} restart={restart}/></Panel>
  </div>
}
function Ops({status,reload,reportError,toast}:any){
 const [liveSync,setLiveSync]=useState<{data:Obj;receivedAt:number;requestedAt:number}|null>(null)
 const [liveSyncFailed,setLiveSyncFailed]=useState(false)
 const liveErrorRef=useRef(false)
 useEffect(()=>{
  let stopped=false,timer:ReturnType<typeof setTimeout>|undefined,controller:AbortController|undefined
  const poll=async()=>{
   controller=new AbortController();const c=controller,requestedAt=Date.now()
   const deadline=setTimeout(()=>c.abort(),10000)
   try{
    const data=await api("/admin/sync/status",{signal:c.signal,cache:"no-store"})
    if(!stopped){setLiveSync({data,receivedAt:Date.now(),requestedAt});setLiveSyncFailed(false);liveErrorRef.current=false}
   }catch(e:any){if(!stopped){setLiveSyncFailed(true);if(!liveErrorRef.current){liveErrorRef.current=true;reportError(e.status===401?e.message:"导入进度刷新暂时失败，正在自动重试")}}}
   finally{clearTimeout(deadline);if(!stopped)timer=setTimeout(poll,2000)}
  }
  void poll();return()=>{stopped=true;clearTimeout(timer);controller?.abort()}
 },[])
 const effectiveStatus=liveSync?{...status,sync:liveSync.data}:status
 const sync=effectiveStatus?.sync||{},snap=status?.snapshot||{},settings=status?.settings||{}
 const [tab,setTab]=useState<(typeof syncTabs)[number][0]>('overview')
 const [busy,setBusy]=useState(false),[runs,setRuns]=useState<Obj[]>([])
 const [runsError,setRunsError]=useState(false),[runsLoading,setRunsLoading]=useState(false),[runsRefresh,setRunsRefresh]=useState(0)
 const bulkActive=['running','stopping'].includes(sync.bulk_import?.state)
 const syncState=bulkActive?(sync.bulk_import.catchup?'快速追平中':'历史导入中'):sync.running?'同步中':sync.paused?'已暂停':sync.last_error?'异常':'待命'
 useEffect(()=>{
  if(tab!=='history')return
  const controller=new AbortController()
  setRunsLoading(true);setRunsError(false)
  api('/sync/runs',{signal:controller.signal}).then(next=>{if(!controller.signal.aborted)setRuns(next)}).catch(()=>{if(!controller.signal.aborted)setRunsError(true)}).finally(()=>{if(!controller.signal.aborted)setRunsLoading(false)})
  return()=>controller.abort()
 },[tab,sync.last_finished,runsRefresh])
 async function act(action:string){setBusy(true);try{await post('/admin/sync',{action});await reload();toast('操作已提交')}catch(e:any){reportError(e.message)}finally{setBusy(false)}}
 return <div className="space-y-4">
  <Panel title="同步控制" extra={<div className="flex flex-wrap items-center gap-2">
   <Badge tone={bulkActive||sync.paused||sync.running?'warn':sync.last_error?'bad':'neutral'}>{syncState}</Badge>
   <Btn icon="refresh" primary disabled={busy||sync.running||sync.paused||status?.mode!=='mirror'} onClick={()=>act('trigger')}>立即同步</Btn>
   <Btn disabled={busy||bulkActive||status?.mode!=='mirror'} onClick={()=>act(sync.paused?'resume':'pause')}>{sync.paused?'恢复同步':'暂停同步'}</Btn>
  </div>}>
   {sync.last_error&&<p className="break-all px-5 py-3 text-sm text-rose-700">上次同步错误：{errorNames[sync.last_error]||sync.last_error}</p>}
   {sync.intent?.error&&<p role="alert" className="px-5 py-3 text-sm text-rose-700">同步状态安全检查：{errorNames[sync.intent.error]||sync.intent.error}。请确认数据源后手动恢复。</p>}
   {sync.intent?.recovered_at>0&&<p className="px-5 py-3 text-sm text-emerald-700">已在进程重启后自动恢复同步 · {date(sync.intent.recovered_at)}</p>}
  </Panel>
  <PageTabs id="sync" label="数据源与同步" tabs={syncTabs} value={tab} onChange={setTab}/>
  <div role="tabpanel" id="sync-panel-overview" aria-labelledby="sync-tab-overview" hidden={tab!=='overview'}>
   <Panel title="同步概况">
    {sync.catchup_tuning&&<div className="pt-4"><CatchupTuning sync={sync}/></div>}
    <dl className="grid grid-cols-2 gap-4 p-5 xl:grid-cols-4">{[
     ['数据截至',date(snap.data_as_of)],['数据延迟',status?.lag_seconds>=0?pretty(status.lag_seconds)+' 秒':'—'],['最近一轮读取行数',pretty(sync.rows)],['数据源模式',status?.mode==='mirror'?'单 PG 只读':'合成演示'],
     ['上轮开始',date(sync.last_started)],['上轮结束',date(sync.last_finished)],['同步周期',pretty(settings.SyncIntervalSeconds)+' 秒'],['修正窗口',pretty(settings.CorrectionSeconds)+' 秒'],['历史回扫范围',pretty(status?.history_days)+' 天'],['Redis',status?.redis_ok?'可用':'异常']
    ].map(([label,value])=><div key={label} className="min-w-0"><dt className="text-xs text-muted">{label}</dt><dd className="mt-1 break-words font-medium tabular-nums">{value}</dd></div>)}</dl>
   </Panel>
  </div>
  <div role="tabpanel" id="sync-panel-import" aria-labelledby="sync-tab-import" hidden={tab!=='import'}>
   <BulkImportPanel status={effectiveStatus} liveSyncReceivedAt={liveSync?.receivedAt} liveSyncRequestedAt={liveSync?.requestedAt} liveSyncFailed={liveSyncFailed} reload={reload} api={api} post={post} reportError={reportError} toast={toast} Modal={Modal} Btn={Btn} Badge={Badge}/>
  </div>
  <div role="tabpanel" id="sync-panel-source" aria-labelledby="sync-tab-source" hidden={tab!=='source'} className="space-y-4">
   <Panel title="数据源表检查">
    <div className="grid gap-3 p-4 sm:grid-cols-2 xl:grid-cols-3">{[...syncKinds,'channels','users'].map(key=>{
     const checked=sync.inventory?.[key]
     return <div key={key} className="flex items-center justify-between gap-2 rounded-lg border border-line p-3 text-sm"><span>{catName[key]||(key==='channels'?'渠道表':'用户表')}</span><Badge tone={checked===true?'good':checked===false?'bad':'neutral'}>{checked===true?'通过':checked===false?'缺失':'待检查'}</Badge></div>
    })}</div>
   </Panel>
   <Panel title="各数据集同步水位">
    <p className="px-5 py-3 text-xs text-muted">成功空扫描仍保存扫描水位；空尾起点与最后观察到的新增记录独立记录，不能作为跨库数据完整性证明。</p>
    <div className="overflow-x-auto"><table><thead><tr><th>分类</th><th>新增水位（原始时间戳）</th><th>源 ID</th><th>修正游标</th><th>修正截止</th><th>历史回扫</th><th>扫描至</th><th>最后新增记录</th><th>新增扫描空尾起点</th></tr></thead><tbody>{syncKinds.map(key=>{
     const p=snap.progress?.[key]||{}
     return <tr key={key}><td>{catName[key]}</td><td className="num">{pretty(p.new?.stamp)}</td><td>{pretty(p.new?.id)}</td><td>{key==='task'?<><span>{date(p.repair?.stamp)}</span><div className="text-[10px] text-muted">updated_at · ID {pretty(p.repair?.id)}</div></>:pretty(p.repair?.stamp)}</td><td>{pretty(p.repair_end)}</td><td>{date(p.history_checked_at)}</td><td>{date(p.as_of)}</td><td>{date(p.last_created_at)}</td><td>{p.empty_tail?.stamp>0?<span className="text-amber-700">{date(Math.floor(p.empty_tail.stamp/(key==='drawing'?1000:1)))}</span>:"—"}</td></tr>
    })}</tbody></table></div>
   </Panel>
  </div>
  <div role="tabpanel" id="sync-panel-consistency" aria-labelledby="sync-tab-consistency" hidden={tab!=='consistency'}>
   {tab==='consistency'&&<DataConsistencyPanel status={effectiveStatus} api={api} post={post} reload={reload} reportError={reportError} toast={toast} Panel={Panel} Btn={Btn} Badge={Badge} Modal={Modal}/>}
  </div>
  <div role="tabpanel" id="sync-panel-history" aria-labelledby="sync-tab-history" hidden={tab!=='history'}>
   <Panel title="最近同步记录（最多 100 轮）" extra={<Btn icon="refresh" disabled={runsLoading} onClick={()=>setRunsRefresh(n=>n+1)}>刷新记录</Btn>}>
    {runsError&&<p role="alert" className="px-5 py-3 text-sm text-rose-700">读取同步记录失败，请刷新重试。{runs.length>0?'下方保留上次读取的记录。':''}</p>}
    {!runs.length?(runsLoading?<p role="status" className="p-5 text-sm text-muted">正在读取同步记录…</p>:!runsError&&<Empty text="暂无同步记录"/>):<div className="overflow-x-auto"><table><thead><tr><th>开始</th><th>结束</th><th>类型</th><th>读取行数</th><th>结果</th><th>快照</th><th>错误</th></tr></thead><tbody>{runs.map((v,i)=><tr key={i}>
     <td>{date(v.started)}</td><td>{date(v.finished)}</td><td>{v.kind==='bulk'?'历史批量':'普通同步'}</td><td>{pretty(v.rows)}</td><td><Badge tone={v.result==='success'?'good':v.result==='stopped'?'warn':'bad'}>{v.result==='success'?'成功':v.result==='stopped'?'已停止':'失败'}</Badge></td><td className="font-mono text-xs">{v.snapshot_id}</td><td className="max-w-xs truncate" title={v.error}>{v.error||'—'}</td>
    </tr>)}</tbody></table></div>}
   </Panel>
  </div>
 </div>
}
function SnapshotStorage({reportError,toast}:any){
 const confirmAction=useConfirm()
 const [value,setValue]=useState<Obj|null>(null),[busy,setBusy]=useState(false),[loadError,setLoadError]=useState('')
 const mutationEpoch=useRef(0),posting=useRef(false)
 useEffect(()=>{let alive=true,running=false;async function load(){if(running)return;running=true;try{const epoch=mutationEpoch.current;const v=await api('/admin/storage/gc');if(alive&&epoch===mutationEpoch.current&&!posting.current){setValue(v);setLoadError('')}}catch(e:any){if(alive)setLoadError(e.message)}finally{running=false}}
  void load();const timer=window.setInterval(()=>void load(),4000);return()=>{alive=false;window.clearInterval(timer)}
 },[])
 const cfg=value?.config||{},state=value?.status||{},plan=state.plan
 const taskActive=['queued','running','canceling'].includes(state.state),running=busy||taskActive,canApply=['manual','auto'].includes(cfg.mode)
 const canDelete=canApply&&!running&&!!plan&&state.state==='success'&&state.action==='preview'&&!!(plan.expired_manifests||plan.unreferenced_parquet)
 const bulk=state.action==='bulk'?state.bulk:null
 const total=Number(bulk?.total_manifests||0)+Number(bulk?.total_parquet||0),done=Number(bulk?.removed_manifests||0)+Number(bulk?.removed_parquet||0),progress=total?Math.min(100,Math.round(done/total*100)):0
 const phases:Obj={queued:'排队中',scanning:'重新核对引用',sweeping:'安全回收中',waiting:'等待安全窗口',yielding:'批次间让行',finished:'本次任务结束',canceled:'已停止',deferred:'等待超限，需重新检测',failed:'回收失败'}
 const used=value?.capacity_known?value.used_percent:undefined
 async function action(kind:'preview'|'apply'|'bulk'|'cancel'){
  if(posting.current||busy)return
  const deleting=kind==='apply'||kind==='bulk'
  if(deleting){
   if(!canDelete||!plan)return
   if(!await confirmAction({
    title:kind==='bulk'?'确认批量安全回收':'确认安全回收',
    message:kind==='bulk'?'将连续分批回收本次预览中仍然无引用的历史文件。每批重新核对当前快照和任务引用，新增、已变化或重新受保护的文件不会纳入本次回收。任务可随时停止，已删除的文件不会恢复。':'将按当前预览回收一批无引用的历史文件。当前快照及任务引用受保护；如果计划发生变化，服务端将拒绝执行。',
    confirmLabel:kind==='bulk'?'开始批量回收':'确认回收',danger:true,
    details:[{label:'回收范围',value:kind==='bulk'?'本次预览的可回收项':'一批无引用历史文件'},{label:'待回收清单',value:pretty(plan.expired_manifests||0)},{label:'待回收 Parquet',value:pretty(plan.unreferenced_parquet||0)},{label:'预计可释放空间',value:formatBytes(plan.reclaimable_bytes||0)},{label:'单批上限',value:pretty(cfg.batch||512)+' 项'}]
   }))return
  }
  if(kind==='cancel'&&(!state.job_id||state.action!=='bulk'||!taskActive||state.state==='canceling'))return
  if(posting.current)return
  posting.current=true;mutationEpoch.current++;setBusy(true)
  try{
   const body=deleting?{action:kind,current:plan.current,plan_sha256:plan.plan_sha256}:kind==='cancel'?{action:kind,job_id:state.job_id}:{action:kind}
   const response=await post('/admin/storage/gc',body)
   setValue(old=>old?{...old,status:response}:old)
   toast(kind==='preview'?'已提交存储检测':kind==='bulk'?'批量回收任务已提交':kind==='cancel'?'已请求停止批量回收':'已提交安全回收任务')
  }catch(e:any){reportError(e.message)}finally{mutationEpoch.current++;posting.current=false;setBusy(false)}
 }
 const labels:Obj={off:'已关闭',preview:'只读检测',manual:'手动回收',auto:'自动回收',idle:'尚未检测',queued:'排队中',running:'运行中',success:'完成',failed:'失败',deferred:'等待安全执行窗口',canceling:'正在停止',canceled:'已停止'}
 const tone=state.state==='failed'?'bad':['deferred','canceling','canceled'].includes(state.state)?'warn':state.state==='success'?'good':'neutral'
 return <Panel title="快照与磁盘空间" extra={<div className="flex flex-wrap items-center gap-2"><Badge tone={tone}>{labels[state.state]||'尚未检测'}</Badge><Btn icon="refresh" disabled={!value||running||cfg.mode==='off'} onClick={()=>void action('preview')}>检测可回收空间</Btn><Btn disabled={!canDelete} onClick={()=>void action('apply')}>安全回收一批</Btn><Btn danger disabled={!canDelete} onClick={()=>void action('bulk')}>批量安全回收</Btn>{bulk&&taskActive&&<Btn disabled={busy||state.state==='canceling'} onClick={()=>void action('cancel')}>{state.state==='canceling'?'正在停止…':'停止批量回收'}</Btn>}</div>}>
  <div className="space-y-4 p-5">
   {loadError&&<div role="alert" className="text-sm text-rose-700">存储状态读取失败：{loadError}</div>}
   <div className="flex flex-wrap items-center justify-between gap-2 text-sm"><span className="font-medium">磁盘已用 {used===undefined?'—':used.toFixed(1)+'%'}</span><span className="text-muted">剩余 {value?.capacity_known?formatBytes(value.free_bytes):'—'} / {value?.capacity_known?formatBytes(value.capacity_bytes):'—'}</span></div>
   {used!==undefined&&<div className="h-2 overflow-hidden rounded-full bg-slate-100"><div className={'h-full rounded-full '+(used>=cfg.urgent_percent?'bg-rose-500':used>=cfg.warn_percent?'bg-amber-500':'bg-emerald-500')} style={{width:Math.max(0,Math.min(100,used))+'%'}}/></div>}
   {used!==undefined&&used>=cfg.warn_percent&&<div className="rounded-lg bg-amber-50 p-3 text-sm text-amber-800">{used>=cfg.urgent_percent?'磁盘达到优先回收水位':'磁盘达到预警水位'}。{cfg.mode!=='auto'?'当前未启用定时物理回收，请检查可回收空间。':'自动任务会尝试在安全窗口回收。'}</div>}
   {bulk&&<div data-testid="snapshot-gc-bulk" className="rounded-lg border border-line bg-slate-50/80 p-4 space-y-3">
    <div className="flex flex-wrap items-center justify-between gap-2"><div className="font-semibold">批量回收进度 <span className="ml-2 text-xs font-normal text-muted">{state.state==='canceling'?'正在停止':phases[bulk.phase]||labels[state.state]}</span></div><span className="text-sm tabular-nums">{pretty(done)} / {pretty(total)} 项 · {progress}%</span></div>
    <div role="progressbar" aria-label="批量回收进度" aria-valuemin={0} aria-valuemax={100} aria-valuenow={progress} className="h-2 overflow-hidden rounded-full bg-slate-200"><div className="h-full rounded-full bg-emerald-500 transition-all" style={{width:progress+'%'}}/></div>
    <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4"><div>已回收清单 <b>{pretty(bulk.removed_manifests||0)}</b></div><div>已回收 Parquet <b>{pretty(bulk.removed_parquet||0)}</b></div><div>已执行批次 <b>{pretty(bulk.batches||0)}</b></div><div>本次未回收 <b>{pretty(Math.max(0,total-done))}</b></div></div>
    <p className="text-xs leading-5 text-muted">{taskActive?'后台连续分批执行，离开本页不影响任务；当前快照和活跃引用始终受保护。':done<total?'本次未回收项可能已受保护、发生变化或因停止及等待超限而保留。请重新检测后决定是否继续。':'本次预览中的文件条目已回收完毕。请重新检测以获取最新占用。'}</p>
   </div>}
   {bulk&&taskActive&&plan&&<p className="text-xs text-muted">下方空间数据为任务开始前的预览，不代表实时剩余。</p>}
   <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
    {[['快照与清单实际块占用','total_bytes'],['当前有效数据','active_bytes'],['历史版本与任务保护','protected_bytes'],['预计可释放空间','reclaimable_bytes'],['其他暂留 / 外部硬链接','other_bytes']].map(([name,key])=><div key={key} className="rounded-lg border border-line px-3 py-3"><div className="text-xs text-muted">{name}</div><div className="mt-1 text-lg font-semibold">{plan?formatBytes(plan[key]||0):'待检测'}</div></div>)}
   </div>
   <div className="grid gap-2 text-sm sm:grid-cols-2">
    <div>回收模式：<strong>{labels[cfg.mode]||'—'}</strong></div><div>保护策略：至少 {value?.keep_versions||8} 版 / {Math.round((value?.grace_seconds||1800)/60)} 分钟，活跃任务另行保护</div>
    <div>自动周期：{cfg.interval_seconds?cfg.interval_seconds/60+' 分钟':'—'} · 每批最多 {cfg.batch||'—'} 个条目</div><div>待回收清单：{plan?pretty(plan.expired_manifests):'—'} · Parquet：{plan?pretty(plan.unreferenced_parquet):'—'}</div>
    <div>最近检测：{state.finished_at?date(state.finished_at):'—'}</div><div>最近回收：{state.last_apply_at?date(state.last_apply_at):'—'}{state.last_apply&&' · 清单 '+pretty(state.last_apply.removed_manifests)+' / 文件 '+pretty(state.last_apply.removed_parquet)}</div>
   </div>
   {state.error&&<div role="status" className="break-all rounded-lg bg-slate-50 p-3 text-sm">{state.error}</div>}
   {!bulk&&state.result?.more&&<p className="text-xs text-muted">本轮为限量回收，仍有历史文件待处理。自动模式会继续尝试；手动模式请重新检测后执行。</p>}
   <p className="text-xs leading-6 text-muted">这里只计算当前仓库 immutable / manifests 的实际磁盘块，按 inode 去重，不包含备份、临时盘和导出。保留的历史业务数据不按快照版本年龄删除；只有无有效引用文件可回收。物理回收模式在系统设置的资源分组中调整，保存后重启生效。</p>
  </div>
 </Panel>
}
function Snapshots({status,reload,reportError,toast}:any){
 const confirmAction=useConfirm()
 const [rows,setRows]=useState<Obj[]>([]),[busy,setBusy]=useState(false)
 async function load(){try{setRows(await api('/snapshots'))}catch(e:any){reportError(e.message)}}
 useEffect(()=>{load()},[status?.snapshot?.snapshot_id])
 async function verify(){setBusy(true);try{await post('/admin/verify',{});toast('当前快照文件校验通过')}catch(e:any){reportError(e.message)}finally{setBusy(false)}}
 async function rollback(r:Obj){if(busy||!await confirmAction({title:'确认回退快照',message:'将发布一个引用所选旧版本的新快照，同步水位也将回退，原文件不会被删除。',confirmLabel:'确认回退',danger:true,details:[{label:'目标快照',value:String(r.snapshot_id)},{label:'当前快照',value:String(status.snapshot.snapshot_id)}]}))return;setBusy(true);try{await post('/admin/rollback',{target:r.snapshot_id,expected:status.snapshot.snapshot_id});await reload();await load();toast('已发布回退版本')}catch(e:any){reportError(e.message)}finally{setBusy(false)}}
 return <div className="space-y-4">{status?.mode==='mirror'&&<SnapshotStorage reportError={reportError} toast={toast}/>}<Panel title="当前快照" extra={<Btn icon="check" onClick={verify} disabled={busy||!status?.snapshot?.snapshot_id}>校验快照</Btn>}><div className="grid gap-4 p-5 sm:grid-cols-2 xl:grid-cols-3">{[['快照 ID',status?.snapshot?.snapshot_id],['数据截至',date(status?.snapshot?.data_as_of)],['生成时间',date(status?.snapshot?.generated_at)],['覆盖起点',date(status?.snapshot?.coverage_start)],['物理文件数',pretty(status?.snapshot?.files)],['物理事件行数（含版本）',pretty(status?.snapshot?.physical_rows)]].map(([k,v])=><div key={k}><div className="text-xs text-muted">{k}</div><div className="mt-1 font-medium break-all">{v||'—'}</div></div>)}</div></Panel><Panel title="近期版本" extra={<Btn icon="refresh" onClick={load}>刷新</Btn>}><div className="overflow-auto"><table><thead><tr><th>Snapshot</th><th>数据截至</th><th>生成时间</th><th>文件</th><th>状态</th><th>操作</th></tr></thead><tbody>{rows.map(r=><tr key={r.snapshot_id}><td className="font-mono text-xs">{r.snapshot_id}</td><td>{date(r.data_as_of)}</td><td>{date(r.generated_at)}</td><td>{r.files}</td><td><Badge tone={r.snapshot_id===status?.snapshot?.snapshot_id?'good':'neutral'}>{r.snapshot_id===status?.snapshot?.snapshot_id?'当前':'旧版本'}</Badge></td><td><Btn disabled={busy||r.snapshot_id===status?.snapshot?.snapshot_id||!status?.sync?.paused||status?.sync?.running} onClick={()=>rollback(r)}>回退</Btn></td></tr>)}</tbody></table>{!rows.length&&<Empty/>}</div></Panel><Panel title="重建与历史保留"><div className="p-5 text-sm leading-7 text-muted">快照版本回收与业务日志保留是两件不同的事：GC 不删除当前有效日志，不改 PostgreSQL。完整源重建请使用新数据卷和相同只读镜像源重新同步；不覆盖当前数据卷。</div></Panel></div>
}
const backupTabs=[['create','创建备份'],['restore','恢复数据'],['verify','归档校验'],['history','备份记录']] as const
function Backups({status,reload,reportError,toast}:any){
 const [tab,setTab]=useState<(typeof backupTabs)[number][0]>('create')
 const [records,setRecords]=useState<Obj[]>([]),[target,setTarget]=useState('none'),[file,setFile]=useState<File|null>(null),[checking,setChecking]=useState(false),[manifest,setManifest]=useState<Obj|null>(null),[backupFormat,setBackupFormat]=useState('archive')
 const [backupTargetID,setBackupTargetID]=useState(''),[deleteSelection,setDeleteSelection]=useState<Obj|null>(null),[deleteAck,setDeleteAck]=useState(false),[deleting,setDeleting]=useState(false)
 async function load(){try{const v=await api('/backups');setRecords(v.records||[]);setTarget(v.target||'none');setBackupTargetID(v.target_id||'')}catch(e:any){reportError(e.message)}}
 useEffect(()=>{load()},[status?.backup?.last?.backup_id])
 const taskController=useBackupTask(api,post,reportError)
 const busy=taskController.busy||!taskController.status||!!taskController.status.active||!!taskController.statusError
 const completedID=taskController.status?.task?.backup_id
 useEffect(()=>{if(completedID)void reload()},[completedID])
 async function removeLocalBackup(){
  if(!deleteSelection||!deleteAck||deleting||busy)return
  const item=deleteSelection;setDeleting(true)
  try{
   const result=await post('/admin/backup/delete',{target:'local',target_id:item.target_id,key:item.object,sha256:item.sha256,bytes:item.bytes,ack:'delete-backup'})
   if(!result.deleted)throw new Error('删除结果未确认')
   setDeleteSelection(null);toast(result.history_warning?'归档已删除，本地历史记录更新失败':'本地归档已删除',result.history_warning?'warning':'success')
   await load();await reload()
  }catch(e:any){reportError(e.message)}finally{setDeleting(false)}
 }
 async function verify(){
  if(!file){reportError('请选择一个 .tar.gz 备份归档');return}
  if(file.size>5*1024*1024*1024){reportError('单个归档超过 5 GiB，当前版本不接受');return}
  setChecking(true);setManifest(null)
  try{
   const res=await fetch(PREFIX+'/admin/backup/verify',{method:'POST',credentials:'same-origin',headers:{'Content-Type':file.type||'application/gzip','X-Analytics-Action':'1'},body:file})
   let body:any={};try{body=await res.json()}catch{}
   if(!res.ok)throw new ApiError(res.status,body.error||'BACKUP_VERIFY_FAILED')
   setManifest(body);toast('归档与原快照清单一致（尚未恢复验收）')
  }catch(e:any){reportError(e.message)}
  finally{setChecking(false)}
 }
 return <div className="space-y-4">
  <PageTabs id="backup" label="备份管理" tabs={backupTabs} value={tab} onChange={setTab}/>
  <div role="tabpanel" id="backup-panel-create" aria-labelledby="backup-tab-create" hidden={tab!=='create'} className="min-w-0 space-y-4">
  <Panel title="备份出口" extra={<Badge tone={target==='none'?'warn':'good'}>{target==='none'?'未配置':target==='local'?'本地目录':'S3 兼容存储'}</Badge>}>
   <div className="grid gap-4 p-5 sm:grid-cols-2 xl:grid-cols-4">
    {[
     ['当前快照',status?.snapshot?.snapshot_id||'—'],
     ['数据截至',date(status?.snapshot?.data_as_of)],
     ['备份目标',target==='none'?'未配置':target==='local'?'本地目录':'S3-compatible'],
     ['最近备份',status?.backup?.last?date(status.backup.last.created_at):'—']
    ].map(([k,v])=><div key={k}><div className="text-xs text-muted">{k}</div><div className="mt-1 break-all font-medium">{v}</div></div>)}
   </div>
   <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line bg-slate-50 px-5 py-4">
    <p className="max-w-3xl text-xs leading-6 text-muted">归档方式兼容原 tar.gz；云对象方式按 SHA-256 复用未变化文件，无压缩、不落地完整归档。两种方式均仅备份已发布快照及白名单元数据，不包含运行配置、spill、临时导出或凭据。对象方式仍需实站验收。</p>
    <div className="flex flex-wrap items-center gap-2">{target==='s3'&&<label className="flex items-center gap-2 text-sm">备份方式<select className="rounded-lg border border-line p-2" value={backupFormat} disabled={busy||checking} onChange={e=>setBackupFormat(e.target.value)}><option value="archive">tar.gz 归档（默认）</option><option value="objects">对象增量（试验）</option></select></label>}<Btn primary icon="download" disabled={busy||checking||target==='none'||(backupFormat==='objects'&&target!=='s3')||!status?.snapshot?.snapshot_id} onClick={()=>taskController.start(backupFormat)}>立即备份</Btn>{target!=='s3'&&backupFormat==='objects'&&<Btn onClick={()=>setBackupFormat('archive')}>切换归档方式</Btn>}</div>
   </div>
  </Panel>
  <BackupTaskPanel controller={taskController} currentSnapshot={status?.snapshot?.snapshot_id} disabled={checking} Panel={Panel} Btn={Btn} Badge={Badge}/>
  </div>
  <div role="tabpanel" id="backup-panel-restore" aria-labelledby="backup-tab-restore" hidden={tab!=='restore'} className="min-w-0">
   <RestorePanel status={status} target={target} api={api} post={post} reload={reload} reportError={reportError} toast={toast} Panel={Panel} Btn={Btn} Badge={Badge} Modal={Modal}/>
  </div>
  <div role="tabpanel" id="backup-panel-verify" aria-labelledby="backup-tab-verify" hidden={tab!=='verify'} className="min-w-0">
  <Panel title="导入归档 / 安全校验" extra={<Badge tone={manifest?'good':'neutral'}>{manifest?'归档与原清单一致':'待校验'}</Badge>}>
   <div className="space-y-4 p-5">
    <div className="rounded-lg border border-amber-200 bg-amber-50 p-4 text-sm leading-6 text-amber-900">直接流式校验归档内容、SHA-256、CURRENT 和原快照清单，不在数据卷暂存上传文件。校验一致不等于恢复验收通过；仍需在新的空目录中执行解压、快照及来源校验，再切换挂载。</div>
    <div className="flex flex-wrap items-end gap-3">
     <label className="flex min-w-0 flex-1 flex-col gap-1.5"><span className="text-xs font-medium text-muted">选择 tar.gz 归档</span><input className="rounded-lg border border-line bg-white px-3 py-2.5 text-sm" type="file" accept=".gz,.tgz,.tar.gz,application/gzip" onChange={e=>{setFile(e.target.files?.[0]||null);setManifest(null)}}/></label>
     <Btn primary disabled={busy||checking||!file} onClick={verify}>{checking?'校验中…':'开始校验'}</Btn>
    </div>
    {file&&<div className="text-xs text-muted">已选择：{file.name} · {formatBytes(file.size)}</div>}
    {manifest&&<div className="grid gap-4 rounded-lg border border-emerald-200 bg-emerald-50 p-4 sm:grid-cols-2 xl:grid-cols-4">
     {[
      ['Backup ID',manifest.backup_id],
      ['Snapshot ID',manifest.snapshot_id],
      ['创建时间',date(manifest.created_at)],
      ['归档文件数',pretty(manifest.files?.length||0)]
     ].map(([k,v])=><div key={k}><div className="text-xs text-emerald-700">{k}</div><div className="mt-1 break-all font-medium text-emerald-950">{v}</div></div>)}
    </div>}
    <p className="text-xs leading-6 text-muted">命令行恢复示例：<code className="rounded bg-slate-100 px-1.5 py-0.5">analytics-site backup verify --archive &lt;归档&gt;</code>。当前页面不提供覆盖式恢复，避免误操作在线数据目录。</p>
   </div>
  </Panel>
  </div>
  <div role="tabpanel" id="backup-panel-history" aria-labelledby="backup-tab-history" hidden={tab!=='history'} className="min-w-0">
  <Panel title="备份记录" extra={<Btn icon="refresh" onClick={load}>刷新</Btn>}><p className="px-5 pt-3 text-xs text-muted">此处是本地历史记录；云端实际存量与删除操作请到恢复数据页刷新云端列表。</p>
   <div className="overflow-auto"><table><thead><tr><th>时间</th><th>Snapshot</th><th>目标</th><th>对象 / 文件</th><th>大小</th><th>SHA-256</th><th>操作</th></tr></thead><tbody>{records.map(r=><tr key={r.backup_id}><td>{date(r.created_at)}</td><td className="font-mono text-xs">{r.snapshot_id}</td><td><Badge tone={r.target==='s3'?'good':'neutral'}>{r.target==='s3'?'S3':'本地'}</Badge><div className="text-xs text-muted">{r.format==='objects'?'对象增量':'归档'}</div></td><td className="max-w-[360px] truncate" title={r.object}>{r.object||r.archive_path||'—'}</td><td className="num">{formatBytes(r.bytes)}<div className="text-xs text-muted">{pretty(r.files)} 个文件</div>{r.format==='objects'&&<div className="text-xs text-muted">上传 {formatBytes(r.uploaded_bytes||0)} · 复用 {formatBytes(r.reused_bytes||0)}</div>}</td><td className="max-w-[220px] truncate font-mono text-xs" title={r.sha256}>{r.sha256||'—'}</td><td>{r.target==='local'&&target==='local'?<Btn danger disabled={busy||deleting||!backupTargetID||!r.sha256||!r.object} onClick={()=>{setDeleteSelection({...r,target_id:backupTargetID});setDeleteAck(false)}}>删除</Btn>:r.target==='s3'&&target==='s3'?<Btn onClick={()=>setTab('restore')}>云端管理</Btn>:<span className="text-xs text-muted">非当前目标</span>}</td></tr>)}</tbody></table>{!records.length&&<Empty text="暂无备份记录"/>}</div>
  </Panel>
  </div>
  {deleteSelection&&<Modal title="删除本地归档" onClose={()=>{if(!deleting)setDeleteSelection(null)}}><div className="space-y-3 text-sm"><p className="break-all">{deleteSelection.object} · {formatBytes(deleteSelection.bytes)}</p><p className="text-rose-700">确认后先核对本地归档大小、SHA-256 和路径，再删除所选文件。此操作不可在分析站撤销；不会删除活动数据仓库。</p><label className="flex gap-2"><input type="checkbox" checked={deleteAck} onChange={e=>setDeleteAck(e.target.checked)}/>确认该备份不再需要。</label><div className="flex justify-end gap-2"><Btn disabled={deleting} onClick={()=>setDeleteSelection(null)}>取消</Btn><Btn danger disabled={deleting||busy||!deleteAck} onClick={removeLocalBackup}>{deleting?'校验并删除中…':'确认删除'}</Btn></div></div></Modal>}
 </div>
}
function Settings({status,reload,reportError,toast}:any){
 const [tab,setTab]=useState('runtime')
 const openRuntime=()=>setTab('runtime')
 return <div className="space-y-4">
  <div role="tablist" aria-label="系统设置" className="flex flex-wrap gap-1 rounded-lg border border-line bg-white p-1">
   { [['runtime','运行配置'],['postgres','PG 健康与维护']].map(([key,label])=><button key={key} role="tab" aria-selected={tab===key} className={'rounded-md px-4 py-2.5 text-sm font-medium '+(tab===key?'bg-accent text-white':'text-muted hover:bg-slate-50')} onClick={()=>setTab(key)}>{label}</button>)}
  </div>
  <div hidden={tab!=='runtime'}><RuntimeConfigCenter status={status} api={api} post={post} reload={reload} reportError={reportError} toast={toast} Panel={Panel} Btn={Btn} Badge={Badge} Modal={Modal}/></div>
  {tab==='postgres'&&<PGHealthCenter status={status} api={api} Panel={Panel} Btn={Btn} Badge={Badge} Modal={Modal} toast={toast} reload={reload} onOpenRuntime={openRuntime}/>}
 </div>
}
const embedParams=new URLSearchParams(window.location.search)
const embedded=embedParams.get('embed')==='1'
const initialPage=embedded&&['overview','logs','rank','bills','error-governance','error-overview'].includes(embedParams.get('page')||'')?embedParams.get('page')!:'overview'
const embeddedRoleAllowed=(role:string)=>initialPage==='error-governance'?role==='embed-error-governance':initialPage==='error-overview'?role==='embed-error-overview':['embed-readonly','embed-bill-write'].includes(role)
type AnalysisView={category:string;preset:string;filters:Obj;start:string;end:string;pageSize:number;dim:string;query:Obj|null;data:Obj|null;rankPage:Obj|null;rankOffset:number;cursorStack:string[];logTotal:number|null;counting:boolean;issuedAt:number;appliedKey:string}
const analysisPages=['overview','logs','rank']
const queryDraftKey=(cat:string,preset:string,start:string,end:string,filters:Obj)=>JSON.stringify([cat,preset,preset==='custom'?start:'',preset==='custom'?end:'',Object.entries(filters).filter(([,v])=>v!==''&&v!==null&&v!==undefined).sort(([a],[b])=>a.localeCompare(b))])
function App(){
 const lifecycle=useEmbedLifecycle()
 const frameActive=lifecycle.active
 const [session,setSession]=useState<boolean|null>(null),[status,setStatus]=useState<Obj>({}),[selectedPage,setPage]=useState(initialPage),[navOpen,setNavOpen]=useState(false)
 const [billWrite,setBillWrite]=useState(!embedded)
 const customerAPIAvailable=!embedded&&status.customer_api_available===true
 const apiPageUnavailable=selectedPage==='customer-api'&&!customerAPIAvailable
 const page=apiPageUnavailable?'overview':selectedPage
 const [overviewTab,setOverviewTab]=useState<OverviewTab>('summary'),[trafficRefresh,setTrafficRefresh]=useState(0)
 const trafficActive=page==='overview'&&overviewTab==='traffic'&&status.mode==='mirror'
 const isQuery=analysisPages.includes(page)&&!trafficActive
 const [category,setCategory]=useState('common'),[preset,setPreset]=useState('today'),[filters,setFilters]=useState<Obj>({}),[start,setStart]=useState(''),[end,setEnd]=useState(''),[query,setQuery]=useState<Obj|null>(null),[data,setData]=useState<Obj|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState('')
 const [toast,setNotice]=useState<{message:string;tone:'success'|'warning'|'error'}|null>(null)
 function setToast(message:string,tone:'success'|'warning'|'error'=message.startsWith('复制失败')?'warning':'success'){setNotice({message,tone})}
 const [dim,setDim]=useState('user'),[rankPage,setRankPage]=useState<Obj|null>(null),[rankOffset,setRankOffset]=useState(0),[cursorStack,setCursorStack]=useState<string[]>(['']),[pageSize,setPageSize]=useState(50),[modal,setModal]=useState<Obj|null>(null),[showColumns,setShowColumns]=useState(false),[selectedCols,setSelectedCols]=useState<Obj>({})
 const seq=useRef(0),active=useRef(false),initialized=useRef(false),detailSeq=useRef(0),statusSeq=useRef(0),statusApplied=useRef(0)
 const [queryJob,setQueryJob]=useState<Obj|null>(null)
 const [retaining,setRetaining]=useState(false)
 const autoAttempt=useRef<Record<string,number>>({}),retainedTicket=useRef(0),bulkSeen=useRef(false),bulkCompletedAt=useRef(0)
 const [refreshFailed,setRefreshFailed]=useState(false)
 const analysisViews=useRef<Record<string,AnalysisView>>({}),queryIssuedAt=useRef(0),appliedKey=useRef('')
 useEffect(()=>{if(!session){analysisViews.current={};autoAttempt.current={};queryIssuedAt.current=0;appliedKey.current='';retainedTicket.current=0;bulkSeen.current=false;bulkCompletedAt.current=0;setRetaining(false);setRefreshFailed(false);setPreset('today');setOverviewTab('summary')}},[session])
 const queryWaiter=useRef<AbortController|null>(null)
 const logRequest=useRef<AbortController|null>(null)
 const countWaiter=useRef<AbortController|null>(null)
 const [logTotal,setLogTotal]=useState<number|null>(null),[counting,setCounting]=useState(false)
 function releaseCount(){const c=countWaiter.current;countWaiter.current=null;c?.abort();setCounting(false)}
 async function countLogs(q:Obj|null){
  if(!frameActive||!embedActiveNow()||!q?.query_id||countWaiter.current)return
  const controller=new AbortController();countWaiter.current=controller;setCounting(true)
  try{
   const result=await waitForQueryJob(api,post,{query_id:q.query_id,operation:'log-count'},()=>{},()=>countWaiter.current===controller,controller.signal)
   if(countWaiter.current===controller&&result)setLogTotal(Number(result.total))
  }catch(e:any){if(countWaiter.current===controller)reportError(e.message)}
  finally{if(countWaiter.current===controller){countWaiter.current=null;setCounting(false)}}
 }
 function releaseQuery(){const c=queryWaiter.current;queryWaiter.current=null;c?.abort();const l=logRequest.current;logRequest.current=null;l?.abort()}
 async function fetchLogPage(path:string,ticket:number){
  if(ticket!==seq.current)return null
  const controller=new AbortController();logRequest.current?.abort();logRequest.current=controller
  try{return await api(path,{signal:controller.signal})}
  finally{if(logRequest.current===controller)logRequest.current=null}
 }
 useEffect(()=>{
  const leave=()=>{seq.current++;releaseQuery();releaseCount()}
  const restore=(event:PageTransitionEvent)=>{if(event.persisted){retainedTicket.current=0;setBusy(false);setRetaining(false);setQueryJob(null)}}
  window.addEventListener('pagehide',leave);window.addEventListener('pageshow',restore)
  return()=>{window.removeEventListener('pagehide',leave);window.removeEventListener('pageshow',restore);leave()}
 },[])
 async function runQueryJob(q:Obj,operation:string,ticket:number,options:Obj={}){
  if(ticket!==seq.current)return {data:null}
  releaseQuery()
  const controller=new AbortController();queryWaiter.current=controller
  try{
   const result=await waitForQueryJob(api,post,{query_id:q.query_id,operation,limit:pageSize,...options},j=>{if(ticket===seq.current)setQueryJob(j)},()=>ticket===seq.current,controller.signal)
   return {data:result}
  }finally{if(queryWaiter.current===controller)queryWaiter.current=null}
 }
 function interruptRetained(){
  if(!retainedTicket.current||retainedTicket.current!==seq.current)return
  retainedTicket.current=0;seq.current++;releaseQuery();setQueryJob(null);setRetaining(false);setBusy(false)
 }
 function cancelQuery(){retainedTicket.current=0;seq.current++;releaseQuery();setQueryJob(null);setRetaining(false);setBusy(false);setToast('已取消本页查询')}
 function reportError(msg:string){if(managedEmbed&&!embedActiveNow()&&msg!==errorNames.LOGIN_REQUIRED)return;setToast(msg,'error');if(msg===errorNames.LOGIN_REQUIRED){announceEmbedFailure();seq.current++;releaseQuery();releaseCount();setSession(false)}}
 useEffect(()=>{
  let disposed=false
  async function bootstrap(){
   let embedTTL:unknown
   try{
    if(embedded){
     const fragment=new URLSearchParams(window.location.hash.slice(1))
     const skey=fragment.get('skey')
     const frame=embedParams.get('frame')||''
     if(!skey||!frame)throw Error('请从运管站重新打开此页面')
     const clean=new URL(window.location.href);clean.hash='';clean.searchParams.delete('skey');window.history.replaceState(null,'',clean.pathname+clean.search)
     const exchanged=await post('/embed/session',{skey,frame,page:initialPage})
     if(!exchanged.session||!embeddedRoleAllowed(exchanged.role))throw Error('嵌入会话交换失败')
     embedSessionToken=exchanged.session;embedTTL=exchanged.expires_in_seconds
    }
    const who=await api('/me');if(embedded&&!embeddedRoleAllowed(who.role))throw Error('嵌入会话身份无效');if(!disposed){setBillWrite(!embedded||who.role==='embed-bill-write');setSession(true);if(embedded)announceEmbedReady(embedTTL)}
   }catch(e:any){if(!disposed){if(embedded)announceEmbedFailure();setError(e.message);setSession(false)}}
  }
  void bootstrap();return()=>{disposed=true}
 },[])
 async function reloadStatus(signal?:AbortSignal){
  const ticket=++statusSeq.current
  try{
   const v=await api('/status',{signal,cache:'no-store'})
   if(signal?.aborted||ticket<statusApplied.current)return null
   statusApplied.current=ticket;setStatus(v);return v
  }catch(e:any){
   if(!signal?.aborted&&ticket>=statusApplied.current){if(e.status===401){announceEmbedFailure();seq.current++;releaseQuery();releaseCount();setSession(false)}else reportError(e.message)}
   return null
  }
 }
 const reload=()=>reloadStatus()
 useEffect(()=>{
  if(!session||!frameActive)return
  let stopped=false,timer:ReturnType<typeof setTimeout>|undefined,controller:AbortController|undefined
  const poll=async()=>{
   controller=new AbortController();const c=controller
   const deadline=setTimeout(()=>c.abort(),15000)
   try{await reloadStatus(c.signal)}finally{clearTimeout(deadline);if(!stopped)timer=setTimeout(poll,5000)}
  }
  void poll();return()=>{stopped=true;clearTimeout(timer);controller?.abort()}
 },[session,page,frameActive])
 useEffect(()=>{if(toast){const timer=setTimeout(()=>setNotice(null),toast.tone==='success'?3500:6000);return()=>clearTimeout(timer)}},[toast])
 async function execute(target=page,cat=category,override?:Obj){
  if(!embedActiveNow())return
  const targetCat=target==='logs'?cat:'common'
  const useFilters:Obj=override?.filters??filters
  const usePreset=override?.preset??preset,useStart=override?.start??start,useEnd=override?.end??end,useSize=override?.pageSize??pageSize,useDim=override?.dim??dim
  const key=queryDraftKey(targetCat,usePreset,useStart,useEnd,useFilters)
  const previous:AnalysisView|null=override?.retained!==undefined?override.retained:target===page&&query&&data&&appliedKey.current===key?{category,preset,filters,start,end,pageSize,dim,query,data,rankPage,rankOffset,cursorStack,logTotal,counting,issuedAt:queryIssuedAt.current,appliedKey:appliedKey.current}:null
  const keep=!!previous?.query&&!!previous?.data&&previous.appliedKey===key
  const ticket=++seq.current;releaseQuery();if(!keep)releaseCount();detailSeq.current++;setModal(null);setBusy(true);retainedTicket.current=keep?ticket:0;setRetaining(keep);setQueryJob(null);setRefreshFailed(false);setError('')
  if(keep&&previous){
   setQuery(previous.query);setData(previous.data);setRankPage(previous.rankPage);setRankOffset(previous.rankOffset);setCursorStack(previous.cursorStack);setLogTotal(previous.logTotal)
   queryIssuedAt.current=previous.issuedAt;appliedKey.current=previous.appliedKey
  }else{
   queryIssuedAt.current=0;appliedKey.current='';setLogTotal(null);setQuery(null);setData(null);setRankPage(null);setRankOffset(0);setCursorStack([''])
  }
  try{
   if(useFilters.channel_id&&!/^[1-9][0-9]*$/.test(String(useFilters.channel_id)))throw new Error('请输入有效渠道 ID，或从下拉匹配中选择渠道名称')
   const body:Obj={snapshot_id:'latest',category:targetCat,preset:usePreset,filters:Object.fromEntries(Object.entries(useFilters).filter(([k,v])=>v!==''&&v!==null&&v!==undefined))}
   if(usePreset==='custom'){const window=parseShanghaiRange({start:useStart,end:useEnd});if(!window)throw new Error('请选择有效的开始和结束时间，查询范围最多366天');body.start=window.start;body.end_exclusive=window.end}
   const issuedAt=Date.now()
   const q=await post('/queries',body)
   if(ticket!==seq.current)return
   const operation=target==='overview'?'statistics':target==='rank'?'rankings':'logs'
   const result=target==='logs'?await fetchLogPage('/queries/'+q.query_id+'/'+operation+'?include_total=0&limit='+useSize,ticket):await runQueryJob(q,operation,ticket,{limit:useSize})
   if(ticket!==seq.current)return
   if(!result?.data)throw new Error('查询没有返回完整结果')
   // Commit result and query context together. Detail/export never sees
   // a new query ID paired with the previous table.
   releaseCount();setQuery(q);setData(result.data);queryIssuedAt.current=issuedAt;appliedKey.current=key
   setRankOffset(0);setCursorStack(['']);setLogTotal(null)
   if(target==='rank')setRankPage(result.data?.[useDim]||null)
   else setRankPage(null)
   if(target==='logs'){
    if(result.data.total_known===true)setLogTotal(Number(result.data.total))
    else void countLogs(q)
   }
  }catch(e:any){if(ticket===seq.current){if(override?.automatic&&keep&&e?.status!==401){setRefreshFailed(true)}else reportError(e.message)}}
  finally{if(ticket===seq.current){retainedTicket.current=0;setRetaining(false);setBusy(false);setQueryJob(null)}}
 }
 useEffect(()=>{if(session&&frameActive&&isQuery&&status?.snapshot?.snapshot_id&&!initialized.current){initialized.current=true;void execute(page,category)}},[session,frameActive,status?.snapshot?.snapshot_id,page,isQuery])
 // Release only this document's waiters. Preserve completed results, drafts
 // and pagination. Never refresh a sleeping frame.
 const previousFrameActive=useRef(frameActive)
 const previousFrameRefresh=useRef(lifecycle.refresh)
 useEffect(()=>{
  const was=previousFrameActive.current,refresh=lifecycle.refresh!==previousFrameRefresh.current
  previousFrameActive.current=frameActive;previousFrameRefresh.current=lifecycle.refresh
  if(!managedEmbed)return
  if(!frameActive){
   seq.current++;detailSeq.current++;releaseQuery();releaseCount()
   retainedTicket.current=0;setBusy(false);setRetaining(false);setQueryJob(null);setModal(null)
   if(!query||!data)initialized.current=false
   return
  }
  if(!session)return
  if(refresh&&isQuery&&initialized.current&&query){void execute(page,category);return}
  // Query handles expire after ten minutes independently of the session.
  // Renew stale handles on return, but don't silently submit draft filters.
  if(!was&&query&&data&&isQuery&&Date.now()-queryIssuedAt.current>=9*60*1000){
   if(appliedKey.current===queryDraftKey(page==='logs'?category:'common',preset,start,end,filters))void execute(page,category)
   return
  }
  if(!was&&page==='logs'&&query&&data&&logTotal===null)void countLogs(query)
 },[frameActive,lifecycle.refresh,session])
 function selectOverviewTab(next:OverviewTab){
  if(next===overviewTab||(next==='traffic'&&status.mode!=='mirror'))return
  setOverviewTab(next)
  if(next==='traffic'){
   // Release only this page's query waiter; keep a completed result and draft filters.
   retainedTicket.current=0;seq.current++;detailSeq.current++;releaseQuery();releaseCount();setQueryJob(null);setBusy(false);setRetaining(false);setModal(null)
   if(!query||!data)initialized.current=false
  }else if(trafficActive){
   if(!query||!data)initialized.current=false
   else if(frameActive&&status?.snapshot?.snapshot_id&&Date.now()-queryIssuedAt.current>=9*60*1000&&appliedKey.current===queryDraftKey('common',preset,start,end,filters))void execute('overview','common')
  }
 }
 function navigate(next:string){
  if(next==='customer-api'&&!customerAPIAvailable)return
  if(next===selectedPage){setNavOpen(false);return}
  if(next==='overview')setOverviewTab('summary')
  // Only keep a completed result with its own pinned query and applied
  // inputs. An edited but unsubmitted filter is not a result cache hit.
  if(analysisPages.includes(page)){
   const valid=(!busy||retaining)&&!!query&&!!data&&appliedKey.current===queryDraftKey(page==='logs'?category:'common',preset,start,end,filters)
   analysisViews.current[page]={category,preset,filters,start,end,pageSize,dim,query:valid?query:null,data:valid?data:null,rankPage:valid?rankPage:null,rankOffset,cursorStack,logTotal,counting,issuedAt:queryIssuedAt.current,appliedKey:appliedKey.current}
  }
  retainedTicket.current=0;seq.current++;releaseQuery();releaseCount();setLogTotal(null);setBusy(false);setRetaining(false);setRefreshFailed(false);setQueryJob(null);setPage(next);setNavOpen(false);setError('');setQuery(null);setData(null);setRankPage(null);setRankOffset(0);setCursorStack(['']);detailSeq.current++;setModal(null)
  if(!analysisPages.includes(next))return
  const saved=analysisViews.current[next]
  const nextCat=next==='logs'?(saved?.category||'common'):'common'
  const inputs={preset:saved?.preset??preset,start:saved?.start??start,end:saved?.end??end,filters:saved?.filters??{},pageSize:saved?.pageSize??pageSize,dim:saved?.dim??dim}
  setCategory(nextCat);setPreset(inputs.preset);setStart(inputs.start);setEnd(inputs.end);setFilters(inputs.filters);setPageSize(inputs.pageSize);setDim(inputs.dim)
  const currentID=status?.snapshot?.snapshot_id
  // A navigation is a deliberate query. Keep a matching prior result
  // visible while the server resolves the latest snapshot (and its cache).
  if(currentID){initialized.current=true;void execute(next,nextCat,{...inputs,retained:saved?.query&&saved.data?saved:null})}
  else initialized.current=false
 }
 useEffect(()=>{if(session&&apiPageUnavailable)navigate('overview')},[session,apiPageUnavailable])
 // Status polling is independent of expensive analytical queries. Coalesce
 // intermediate snapshots, including every committed bulk-import page.
 useEffect(()=>{
  if(bulkImportActive(status))bulkSeen.current=true
  else if(bulkSeen.current){
   bulkSeen.current=false
   if(status?.sync?.bulk_import?.state==='success')bulkCompletedAt.current=Date.now()
  }
 },[status])
 useEffect(()=>{
  const current=status?.snapshot?.snapshot_id,shown=query?.snapshot?.snapshot_id
  if(!session||!frameActive||!isQuery||busy||modal||counting||bulkImportActive(status)||!current||!shown||!data||current===shown)return
  if(page==='logs'&&cursorStack.length!==1||page==='rank'&&rankOffset!==0)return
  const key=queryDraftKey(page==='logs'?category:'common',preset,start,end,filters)
  if(key!==appliedKey.current)return
  const generated=Number(status.snapshot?.generated_at||0),visible=Number(query.snapshot?.generated_at||0)
  if(generated&&visible&&(generated<visible||generated===visible&&current<shown))return
  const now=Date.now(),last=Math.max(queryIssuedAt.current,autoAttempt.current[page]||0)
  // A completed bulk job may bypass the interval exactly once. Failures
  // and canceled attempts are also rate-limited; never loop on a stale ID.
  if(!automaticRefreshDue(now,last,status.settings?.SyncIntervalSeconds,bulkCompletedAt.current))return
  autoAttempt.current[page]=now
  void execute(page,category,{automatic:true})
 },[session,frameActive,page,isQuery,status,busy,modal,counting,query?.query_id,data,category,preset,start,end,filters,cursorStack.length,rankOffset])
 function switchCat(cat:string){if(cat===category){void execute('logs',cat);return}setCategory(cat);setFilters({});void execute('logs',cat,{filters:{}})}
 function switchRank(d:string){
  const key=queryDraftKey('common',preset,start,end,filters)
  if(query&&data&&appliedKey.current===key&&query.snapshot?.snapshot_id===status?.snapshot?.snapshot_id&&Date.now()-queryIssuedAt.current<8*60*1000){void rankLoad(d);return}
  const previous:AnalysisView|null=query&&data&&appliedKey.current===key&&data[d]?{category,preset,filters,start,end,pageSize,dim:d,query,data,rankPage:data[d],rankOffset:0,cursorStack,logTotal,counting,issuedAt:queryIssuedAt.current,appliedKey:appliedKey.current}:null
  setDim(d);void execute('rank','common',{dim:d,retained:previous})
 }
 async function logPage(nextStack:string[],size=pageSize){
  if(!query)return;interruptRetained();setBusy(true);setError('');const ticket=++seq.current;releaseQuery()
  // Pagination uses the same pinned query context; keep its count waiter alive.
  try{const r=await fetchLogPage('/queries/'+query.query_id+'/logs?include_total=0&limit='+size+'&cursor='+encodeURIComponent(nextStack[nextStack.length-1]||''),ticket);if(ticket===seq.current){setData(r.data);setCursorStack(nextStack)}}catch(e:any){if(ticket===seq.current)reportError(e.message)}finally{if(ticket===seq.current)setBusy(false)}
 }
 async function rankLoad(d:string,offset=0,scope?:Obj,title?:string){
  if(!query)return;interruptRetained();setBusy(true);setQueryJob(null);setError('');const ticket=++seq.current;releaseQuery()
  try{if(offset===0&&!scope&&data?.[d]){setRankPage(data[d]);setDim(d);setRankOffset(0);return}const r=await runQueryJob(query,'ranking',ticket,{dimension:d,offset,...(scope||{})});if(ticket!==seq.current)return;if(scope){setModal({title:title||'模型使用明细',kind:'rank',rows:r.data.items,total:r.data.total,dimension:d,scope,offset})}else{setDim(d);setRankOffset(offset);setRankPage(r.data)}}catch(e:any){if(ticket===seq.current)reportError(e.message)}finally{if(ticket===seq.current)setBusy(false)}
 }
 async function detail(row:Obj,scope?:{code:string;ip:string}){
  if(!query)return;interruptRetained();const ticket=++detailSeq.current;setModal({title:'日志详情 · '+row.id,kind:'loading',wide:true})
  try{const args=new URLSearchParams({id:String(row.id),site:row.site,source_id:String(row.source_id)});if(scope){args.set('code',scope.code);args.set('ip',scope.ip)}const r=await api('/queries/'+query.query_id+(scope?'/error-detail?':'/detail?')+args);if(ticket===detailSeq.current)setModal({title:'日志详情 · '+row.id,kind:'detail',row:r.data,category:query.query?.category||category,wide:true})}catch(e:any){if(ticket===detailSeq.current)setModal({title:'日志详情',kind:'error',error:e.message,wide:true})}
 }
 function closeModal(){detailSeq.current++;setModal(null)}
 async function copyLogField(value:string){const copied=await copyLogText(value);setToast(copied?'已复制到剪贴板':'复制失败：浏览器禁止访问剪贴板，请选中文字手动复制',copied?'success':'warning');return copied}
 async function openError(code:string){
  if(!query)return;interruptRetained();setModal({title:code==='stream_error'?'流异常 · IP 分布':'HTTP '+code+' · IP 分布',kind:'loading'})
  try{const r=await api('/queries/'+query.query_id+'/error-ips?code='+encodeURIComponent(code));setModal({title:'错误分析 · '+code,kind:'ips',code,rows:r.data})}catch(e:any){setModal({title:'错误分析',kind:'error',error:e.message})}
 }
 async function errorLogs(row:Obj){const code=modal?.code;if(!query||!code)return;setModal({title:'错误日志 · '+row.ip,kind:'loading'});try{const r=await api('/queries/'+query.query_id+'/error-logs?code='+encodeURIComponent(code)+'&ip='+encodeURIComponent(row.ip));setModal({title:'错误日志 · '+row.ip,kind:'error-logs',rows:r.data,code,ip:row.ip})}catch(e:any){setModal({title:'错误日志',kind:'error',error:e.message})}}
 async function downloadFile(path:string,fallbackName:string){
  const r=await fetch(PREFIX+path,{credentials:embedded?'omit':'same-origin',headers:embedHeaders()})
  if(!r.ok){if(r.status===401&&embedded)announceEmbedFailure();let v:any;try{v=await r.json()}catch{};throw new ApiError(r.status,v?.reason||v?.error||('HTTP '+r.status))}
  const disposition=r.headers.get('Content-Disposition')||''
  const match=disposition.match(/filename\*?=(?:UTF-8''|"([^"]+)"|([^;\s]+))/i)
  const rawName=match?.[1]||match?.[2]
  let filename=fallbackName
  if(rawName){try{filename=decodeURIComponent(rawName)}catch{filename=rawName}}
  const url=URL.createObjectURL(await r.blob())
  const a=document.createElement('a')
  a.href=url
  a.download=filename
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(()=>URL.revokeObjectURL(url),1000)
 }
 async function download(ranking=false){if(!query)return;interruptRetained();const ticket=++seq.current;setBusy(true);try{const r=await fetch(PREFIX+'/queries/'+query.query_id+(ranking?'/ranking-export?dimension='+encodeURIComponent(dim):'/export'),{credentials:embedded?'omit':'same-origin',headers:embedHeaders()});if(!r.ok){if(r.status===401&&embedded)announceEmbedFailure();let v;try{v=await r.json()}catch{}throw new Error(errorNames[v?.error]||v?.error||'导出失败')}const url=URL.createObjectURL(await r.blob());const a=document.createElement('a');a.href=url;a.download=ranking?'analytics-ranking.csv':r.headers.get('Content-Type')?.includes('application/zip')?'analytics-logs.zip':'analytics-logs.csv';document.body.append(a);a.click();a.remove();URL.revokeObjectURL(url);setToast(!ranking&&r.headers.get('Content-Type')?.includes('application/zip')?'导出完成，已自动分卷打包为 ZIP':'导出完成')}catch(e:any){if(ticket===seq.current)reportError(e.message)}finally{if(ticket===seq.current)setBusy(false)}}
 async function logout(){analysisViews.current={};autoAttempt.current={};retainedTicket.current=0;seq.current++;releaseQuery();releaseCount();try{await post('/logout',{})}catch{}initialized.current=false;setSession(false);setStatus({});setQuery(null);setData(null)}
 if(session===null)return <div className="min-h-screen flex items-center justify-center"><Loading/></div>
 if(!session)return embedded?<div className="p-6 text-sm text-red-700">嵌入会话无效或已过期，请从运管站重新打开。{error&&<p>{error}</p>}</div>:<Login onLogin={()=>{initialized.current=false;setSession(true)}}/>
 const snap=status.snapshot||{},stale=status.lag_seconds>Math.max(360,(status.settings?.SyncIntervalSeconds||120)*3)
 const displayedAsOf=isQuery&&query&&data?query.snapshot?.data_as_of:snap.data_as_of
 const currentCols=selectedCols[category]||cols[category]
 const environmentName=status.environment?.name||(status.mode==='mirror'?'PG 镜像':status.mode==='demo'?'演示环境':'')
 return <CurrencyContext.Provider value={status.currency}><div className="min-h-screen lg:flex">{!embedded&&<aside className={'fixed lg:sticky top-0 z-40 h-screen w-[236px] shrink-0 flex-col overflow-y-auto bg-shell text-slate-300 transition-transform lg:translate-x-0 '+(navOpen?'flex translate-x-0':'hidden lg:flex -translate-x-full')}><div className="flex items-center gap-3 px-5 py-6"><div className="rounded-lg bg-teal-600 p-2 text-white"><Icon name="rank" size={24}/></div><div><div className="text-[17px] font-semibold text-white">Analytics Site</div><div className="text-[10px] tracking-widest text-slate-400">NEW API ANALYTICS</div></div></div><div className="mx-4 mb-5 rounded-lg border border-slate-700 bg-slate-800/70 p-3"><div className="flex items-center gap-2 text-xs text-slate-400"><span className={'size-2 shrink-0 rounded-full '+(status.mode==='mirror'?'bg-emerald-400':'bg-amber-400')}/><span className="min-w-0 break-all">{environmentName||'读取运行状态…'}</span></div><div className="mt-2 text-sm font-medium text-slate-100">{status.mode==='mirror'?'单 PG · 只读模式':'隔离数据环境'}</div></div><nav className="space-y-1 px-3"><div className="px-3 pb-2 text-[10px] font-medium uppercase tracking-widest text-slate-500">数据分析</div>{nav.filter(([key])=>key!=='customer-api'||customerAPIAvailable).map(([key,label,icon])=><React.Fragment key={key}>{key===(customerAPIAvailable?'customer-api':'sync')&&<div className="px-3 pt-6 pb-2 text-[10px] font-medium uppercase tracking-widest text-slate-500">系统运维</div>}<button onClick={()=>navigate(key)} className={'flex w-full items-center gap-3 rounded-lg px-3 py-3 text-left '+(page===key?'bg-[#1c3c49] text-teal-200 font-medium':'hover:bg-slate-800')}><Icon name={icon}/><span>{label}</span>{page===key&&<span className="ml-auto h-5 w-0.5 rounded bg-teal-400"/>}</button></React.Fragment>)}</nav><div className="mt-auto border-t border-slate-800 px-5 py-5"><div className="mb-3 flex items-center gap-2 text-xs text-slate-400"><Icon name="shield" size={15}/> 管理员</div><button onClick={logout} className="flex items-center gap-2 text-sm hover:text-white"><Icon name="logout" size={17}/> 退出登录</button></div></aside>}{!embedded&&navOpen&&<div className="fixed inset-0 z-30 bg-slate-900/40 lg:hidden" onClick={()=>setNavOpen(false)}/>}<main data-embedded={embedded} className="analytics-main min-w-0 flex-1"><div className={(page==='error-overview'?'analytics-overview-chrome-hidden ':'')+"analytics-toolbar sticky top-0 z-20 flex min-h-16 flex-wrap items-center gap-3 border-b border-line bg-white/95 px-4 py-3 backdrop-blur md:px-6"}>{!embedded&&<button className="lg:hidden" onClick={()=>setNavOpen(!navOpen)} aria-label="打开菜单"><Icon name="menu"/></button>}<span className="analytics-breadcrumb text-sm text-muted">分析中心 <span className="px-1">/</span></span><span className="font-medium">{pageTitles[page][0]}</span><div className="ml-auto flex items-center gap-3"><Badge tone={status.redis_ok?'good':'bad'}><span className={'size-1.5 rounded-full '+(status.redis_ok?'bg-emerald-600':'bg-rose-600')}/> Redis {status.redis_ok?'正常':'异常'}</Badge><span className="hidden sm:inline text-xs text-muted">Asia/Shanghai</span><Btn icon="refresh" onClick={()=>{reload();if(isQuery)execute();else if(trafficActive)setTrafficRefresh(n=>n+1)}} disabled={isQuery&&busy&&!retaining}>刷新</Btn></div></div><div className="analytics-workspace mx-auto max-w-[1680px] space-y-5 p-4 md:p-6"><header className={(page==='error-overview'?'analytics-overview-chrome-hidden ':'')+"analytics-page-heading flex flex-wrap items-start justify-between gap-3"}><div className="analytics-page-intro min-w-0"><div className="mb-1 flex flex-wrap items-center gap-2">
  <span className="text-[10px] font-semibold tracking-widest text-accent uppercase">Analytics workspace</span>
  {environmentName&&<Badge tone={status.mode==='demo'?'warn':'neutral'}><span className="break-all">{environmentName}</span></Badge>}
  {status.mode&&<span data-testid="app-version" className="text-xs text-muted">版本 <span className="break-all font-mono">{status.version||'未提供'}</span></span>}
 </div><h1 className="text-[27px] font-semibold tracking-tight">{pageTitles[page][0]}</h1><p className="mt-1.5 text-sm text-muted">{trafficActive?'NewAPI 原生小时级调用趋势 · 独立于分析快照':pageTitles[page][1]}</p></div>{!trafficActive&&<div className="analytics-as-of rounded-lg border border-line bg-white px-4 py-3 text-right"><div className="flex items-center justify-end gap-2 text-xs text-muted"><Icon name="clock" size={14}/> {isQuery&&query&&data?'结果截至':'数据截至'} <Badge tone={stale?'warn':snap.snapshot_id?'good':'neutral'}>{!snap.snapshot_id?'等待首次同步':stale?'数据延迟':'可查询'}</Badge></div><div className="num mt-1 font-medium">{date(displayedAsOf)}</div>{isQuery&&query&&data&&query.snapshot?.snapshot_id!==snap.snapshot_id&&<div className="text-xs text-muted">最新快照：{date(snap.data_as_of)}</div>}</div>}</header>{status.mode==='demo'&&<div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-xs text-amber-800">当前为合成演示数据。切换镜像模式时必须使用独立数据卷，配置只读 PostgreSQL。</div>}{page==='overview'&&<PageTabs<OverviewTab> id="overview" label="经营总览功能" tabs={overviewTabs.filter(([key])=>key!=='traffic'||status.mode==='mirror')} value={overviewTab} onChange={selectOverviewTab}/>}
 {page==='overview'&&status.mode==='mirror'&&<div role="tabpanel" id="overview-panel-traffic" aria-labelledby="overview-tab-traffic" hidden={!trafficActive}><TrafficTrend api={api} Panel={Panel} Btn={Btn} active={trafficActive} refreshToken={trafficRefresh}/></div>}
 {page==='overview'&&overviewTabs.filter(([key])=>key!=='traffic'&&key!==overviewTab).map(([key])=><div key={key} id={'overview-panel-'+key} role="tabpanel" aria-labelledby={'overview-tab-'+key} hidden/>)}{isQuery&&<>{page==='logs'&&<div className="analytics-compact-tabs flex flex-wrap gap-1 rounded-lg border border-line bg-white p-1" aria-label="日志分类">{Object.entries(catName).map(([k,v])=><button key={k} aria-label={String(v)} title={String(v)} aria-pressed={category===k} onClick={()=>switchCat(k)} className={'rounded-md px-4 py-2.5 font-medium '+(category===k?'bg-accent text-white':'text-muted hover:bg-slate-50')}><TabText text={String(v)}/></button>)}</div>}<QueryBar key={page+":"+category} dataAsOf={snap.data_as_of} category={page==='logs'?category:'common'} preset={preset} setPreset={(v:string)=>{interruptRetained();setPreset(v)}} filters={filters} setFilters={(v:React.SetStateAction<Obj>)=>{interruptRetained();setFilters(v)}} start={start} end={end} setStart={(v:string)=>{interruptRetained();setStart(v)}} setEnd={(v:string)=>{interruptRetained();setEnd(v)}} onSubmit={()=>execute()} busy={busy&&!retaining} advanced={true}/>{query&&<div className="analytics-query-context flex flex-wrap items-center gap-2 rounded-lg border border-line bg-white px-4 py-3 text-xs text-muted"><Icon name="snapshot" size={15}/><span className="font-mono"> {query.snapshot?.snapshot_id}</span><span>{date(query.query?.start)} — {date(query.query?.end_exclusive)}</span>{query.partial&&<Badge tone="warn">部分数据覆盖</Badge>}{retaining?<span className="ml-auto inline-flex items-center gap-2" role="status"><Icon name="refresh" size={14}/> 后台更新中 <button type="button" className="text-accent" onClick={cancelQuery}>取消刷新</button></span>:query.snapshot?.snapshot_id!==snap.snapshot_id&&<button disabled={busy} className="ml-auto text-accent font-medium" onClick={()=>execute()}>{refreshFailed?'后台更新失败 · 点击重试':bulkImportActive(status)?'导入中 · 可手动更新':'有新数据 · 点击更新'}</button>}</div>}</>}{busy&&!retaining&&isQuery&&(queryJob&&(page==='overview'||page==='rank')?<JobProgress job={queryJob} onCancel={cancelQuery}/>:<Loading/>)}{isQuery&&<div data-testid="analysis-results" className="space-y-4" aria-busy={busy&&!retaining} role={page==='overview'?'tabpanel':undefined} id={page==='overview'?'overview-panel-'+overviewTab:undefined} aria-labelledby={page==='overview'?'overview-tab-'+overviewTab:undefined}>{page==='overview'&&(!busy||retaining)&&<Overview stats={data} tab={overviewTab} openError={openError}/>}
 {page==='logs'&&(!busy||retaining)&&<Panel title={catName[category]} extra={<div className="flex flex-wrap gap-2"><Btn onClick={()=>setShowColumns(!showColumns)}>列设置</Btn>{category==='common'&&embedded&&<Btn icon="download" onClick={()=>download(false)} disabled={!query}>CSV 导出</Btn>}</div>}>{showColumns&&<div className="flex flex-wrap gap-3 border-b border-line bg-slate-50 p-4">{availableCols(category).map((k:string)=><label key={k} className="flex gap-1.5 text-xs"><input type="checkbox" checked={currentCols.includes(k)} onChange={e=>setSelectedCols(old=>({...old,[category]:e.target.checked?availableCols(category).filter((x:string)=>currentCols.includes(x)||x===k):currentCols.filter((x:string)=>x!==k)}))}/>{labels[k]||k}</label>)}</div>}<LogTable rows={data?.items||[]} columns={currentCols} labels={labels} onRow={detail} onCopy={copyLogField} empty={<Empty/>}/><footer className="flex flex-wrap items-center justify-between gap-3 p-4 text-xs text-muted"><div className="flex flex-wrap items-center gap-2"><span>{logTotal!==null?'总计 '+pretty(logTotal):counting?'正在精确统计总数…':'总数未统计'} · 第 {cursorStack.length} 页</span>{logTotal===null&&query&&data&&<Btn onClick={()=>{interruptRetained();if(counting)releaseCount();else void countLogs(query)}}>{counting?'取消统计':'统计总数'}</Btn>}</div><div className="flex items-center gap-2"><select className="rounded-lg border border-line p-2" value={pageSize} onChange={e=>{const n=Number(e.target.value);setPageSize(n);logPage([''],n)}}>{[20,50,100,200].map(n=><option key={n}>{n}</option>)}</select><Btn disabled={cursorStack.length===1||!query} onClick={()=>logPage(cursorStack.slice(0,-1))}>上一页</Btn><Btn disabled={!data?.next_cursor||!query} onClick={()=>logPage([...cursorStack,data.next_cursor])}>下一页</Btn></div></footer></Panel>}
 {page==='rank'&&(!busy||retaining)&&<div className="space-y-4"><Panel title="五维分类排行" extra={<div className="flex items-center gap-2"><Badge>按消耗金额降序</Badge><Btn icon="download" onClick={()=>download(true)} disabled={!query}>排行导出</Btn></div>}><div className="analytics-compact-tabs flex flex-wrap gap-1.5 border-b border-line p-3" aria-label="排行维度">{['user','token','group','model','channel'].map(k=><button key={k} aria-label={rankName[k]+'排行'} title={rankName[k]+'排行'} aria-pressed={dim===k} onClick={()=>switchRank(k)} className={'rounded-md px-4 py-2.5 font-medium '+(dim===k?'bg-accent text-white':'text-muted hover:bg-slate-100')}><TabText text={rankName[k]+'排行'} short={rankName[k]}/></button>)}</div><RankTable rows={rankPage?.items||[]} dimension={dim} offset={rankOffset} onCopy={copyLogField} onDrilldown={['token','group','channel'].includes(dim)?(r:Obj)=>dim==='token'?rankLoad('token-model',0,{token_id:String(r.token_id)},'令牌 · '+r.token_name+' · 模型明细'):dim==='group'?rankLoad('group-model',0,{group_name:String(r.group_name??'')},'分组 · '+r.group_name+' · 模型明细'):rankLoad('channel-model',0,{channel_id:String(r.channel_id),channel_name:String(r.channel_name??'')},'渠道 · '+r.channel_name+' · 模型明细'):undefined} empty={<Empty/>}/><footer className="flex items-center justify-between p-4 text-xs text-muted"><span>共 {pretty(rankPage?.total)} 条 · 第 {Math.floor(rankOffset/pageSize)+1} 页</span><div className="flex gap-2"><Btn disabled={rankOffset===0} onClick={()=>rankLoad(dim,Math.max(0,rankOffset-pageSize))}>上一页</Btn><Btn disabled={rankOffset+pageSize>=Number(rankPage?.total||0)} onClick={()=>rankLoad(dim,rankOffset+pageSize)}>下一页</Btn></div></footer></Panel><p className="text-xs text-muted">同一快照和时间窗口，精确请求身份统计。完整自然日优先使用 Parquet 请求状态汇总，边界日读取窄事实；真实规模性能验收仍待完成。</p></div>}
 </div>}
 {page==='logs'&&!embedded&&<LogExportPanel query={query} enabled={category==='common'&&!busy&&query?.query?.category==='common'} api={api} post={post} Panel={Panel} Btn={Btn} Badge={Badge} toast={setToast} reportError={reportError}/>}
 {page==='bills'&&<BillExportPanel status={status} api={api} post={post} active={frameActive} refreshToken={lifecycle.refresh} embedded={embedded} canWrite={billWrite} downloadFile={downloadFile} reportError={reportError} toast={setToast} Panel={Panel} Btn={Btn} Badge={Badge} Modal={Modal}/>}
 {page==='customer-api'&&<CustomerAPICenter api={api} Panel={Panel} Btn={Btn} Badge={Badge} toast={setToast}/>}
 {page==='sync'&&<Ops status={status} reload={reload} reportError={reportError} toast={setToast}/>}
 {page==='resources'&&<ResourcesPage status={status}/>}
 {page==='snapshot'&&<Snapshots status={status} reload={reload} reportError={reportError} toast={setToast}/>}
 {page==='backup'&&<Backups status={status} reload={reload} reportError={reportError} toast={setToast}/>}
 {page==='preaggregates'&&<QueryMaintenance status={status} api={api} post={post} reload={reload} reportError={reportError} toast={setToast} Panel={Panel} Btn={Btn} Badge={Badge}/>}
 {(page==='error-governance'||page==='error-overview')&&<ErrorAttributionCenter overviewOnly={page==='error-overview'} api={api} post={post} Panel={Panel} Btn={Btn} active={frameActive} refreshToken={lifecycle.refresh}/>}
 {page==='settings'&&<Settings status={status} reload={reload} reportError={reportError} toast={setToast}/>}
 <footer className="flex flex-wrap justify-between gap-2 border-t border-line pt-4 text-xs text-muted"><span>Analytics Site{status.version?' '+status.version:''}{environmentName?' · '+environmentName:''}</span><span>Go / DuckDB / Parquet / Redis · 不回退 PG 查询</span></footer></div></main>
 {toast&&<div role={toast.tone==='error'?'alert':'status'} className={'fixed right-4 bottom-5 z-[60] flex max-w-[calc(100vw-32px)] items-center gap-2 rounded-xl border px-4 py-3 shadow-lg '+(toast.tone==='success'?'border-emerald-200 bg-emerald-50 text-emerald-800':toast.tone==='warning'?'border-amber-200 bg-amber-50 text-amber-800':'border-rose-200 bg-rose-50 text-rose-800')}><Icon name={toast.tone==='success'?'check':'alert'}/><span className="break-words">{toast.message}</span></div>}
 {modal&&<Modal title={modal.title} onClose={closeModal} wide={modal.kind==='rank'?'rank':modal.wide||modal.kind==='detail'}>{modal.kind==='loading'?<Loading/>:modal.kind==='error'?<ErrorBanner message={modal.error}/>:modal.kind==='ips'?<DataTable rows={modal.rows} columns={['ip','error_count','success_count']} actionLabel="日志下钻" action={errorLogs}/>:modal.kind==='error-logs'?<LogTable rows={modal.rows} columns={['created_at','channel_id','username','model_name','status_code','ip','request_id','upstream_request_id']} labels={labels} onRow={row=>detail(row,{code:modal.code,ip:modal.ip})} onCopy={copyLogField} empty={<Empty/>}/>:modal.kind==='rank'?<><RankTable rows={modal.rows||[]} dimension={modal.dimension||"token-model"} offset={modal.offset||0} onCopy={copyLogField} empty={<Empty/>}/><footer className="flex items-center justify-between gap-3 py-3 text-xs text-muted"><span>共 {pretty(modal.total)} 条</span><div className="flex gap-2"><Btn disabled={busy||!modal.offset} onClick={()=>rankLoad(modal.dimension,Math.max(0,modal.offset-pageSize),modal.scope,modal.title)}>上一页</Btn><Btn disabled={busy||Number(modal.offset||0)+pageSize>=Number(modal.total||0)} onClick={()=>rankLoad(modal.dimension,Number(modal.offset||0)+pageSize,modal.scope,modal.title)}>下一页</Btn></div></footer></>:<LogDetail row={modal.row||{}} category={modal.category} onCopy={copyLogField}/>}</Modal>}
 </div></CurrencyContext.Provider>
}
createRoot(document.getElementById('root')!).render(<ConfirmProvider Btn={Btn} Icon={Icon}><App/></ConfirmProvider>)
