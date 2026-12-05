import {embedActiveNow} from './embedLifecycle'
import {useConfirm} from './ConfirmDialog'
import {useEffect,useMemo,useRef,useState} from 'react'
import BillPreviewTables from './BillPreviewTables'
import DateRangePicker,{parseShanghaiRange} from './DateRangePicker'
import FilterCombobox from './FilterCombobox'
import {quotaCny} from './currency'
import {formatBytes} from './ResourceDiagnostics'

type Obj=Record<string,any>

type Props={
 api:(path:string,opts?:RequestInit)=>Promise<any>
 post:(path:string,body:Obj)=>Promise<any>
 embedded?:boolean
 canWrite?:boolean
 active?:boolean
 refreshToken?:number
 downloadFile?:(path:string,fallbackName:string)=>Promise<void>
 status:Obj
 Panel:any
 Btn:any
 Badge:any
 Modal:any
 reportError:(message:string)=>void
 toast:(message:string)=>void
}

function shanghaiDate(epoch:number|undefined):string{
 const value=epoch&&epoch>0?epoch*1000:Date.now()
 return new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date(value))
}

function previousMonthStart(value:string):string{
 const [year,month]=value.split('-').map(Number)
 return new Date(Date.UTC(year,month-2,1)).toISOString().slice(0,10)
}
function monthStart(value:string):string{
 const [year,month]=value.split('-').map(Number)
 return new Date(Date.UTC(year,month-1,1)).toISOString().slice(0,10)
}

function displayQuota(value:any):string{
 const n=Number(value)
 return Number.isFinite(n)?n.toLocaleString('zh-CN'):'—'
}

function billActive(job:Obj|null){return job?.state==='pending'||job?.state==='running'}
function billSubject(scope?:Obj){
 const subjects=[]
 if(scope?.user_id>0)subjects.push('用户 '+(scope.user_name?`${scope.user_name}（ID ${scope.user_id}）`:`名称未记录（ID ${scope.user_id}）`))
 if(scope?.token_id>0)subjects.push('令牌 '+(scope.token_name?`${scope.token_name}（ID ${scope.token_id}）`:`名称未记录（ID ${scope.token_id}）`))
 if(scope?.channel_id>0)subjects.push('渠道 ID '+scope.channel_id)
 return subjects.join(' · ')||'未指定（旧账单）'
}

const billStates:Record<string,string>={pending:'排队中',running:'生成中',succeeded:'已完成',failed:'失败',canceled:'已取消',voided:'已作废'}
const billPhases:Record<string,string>={recovering:'恢复已完成日期',starting:'准备计算',generating:'生成明细',archive:'生成完整 ZIP',excel:'生成 Excel',publishing:'提交账单',publication_pending:'等待恢复发布',canceling:'取消中',published:'已发布',queued:'排队中'}
const billTone=(state:string)=>state==='succeeded'?'good':state==='failed'?'bad':state==='voided'||state==='canceled'?'warn':'neutral'
const billDownloadable=(job:Obj)=>job.state==='succeeded'&&job.preview_confirmed&&job.artifacts?.length>0
const billMainFile=(artifact:Obj)=>artifact.kind==='archive'||artifact.kind==='excel'
const billArtifactPath=(job:Obj,artifact:Obj)=>'/bills/'+encodeURIComponent(job.id)+'/artifacts/'+encodeURIComponent(artifact.id)
const billFileURL=(job:Obj,artifact:Obj)=>'/api/analytics/v1'+billArtifactPath(job,artifact)
const billTime=(epoch?:number)=>epoch?new Date(epoch*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
function billAmount(job:Obj){
 const currency=job.scope?.currency
 return currency?.QuotaPerUnit>0&&currency?.Rate>0?quotaCny(job.quota,currency):'—'
}

export default function BillExportPanel({api,post,embedded=false,canWrite=!embedded,active=true,refreshToken=0,downloadFile,status,Panel,Btn,Badge,Modal,reportError,toast}:Props){
 const confirmAction=useConfirm()
 const snapshot=status?.snapshot||{}
 const latest=shanghaiDate(snapshot.data_as_of)
 const [start,setStart]=useState(()=>previousMonthStart(latest))
 const [endExclusive,setEndExclusive]=useState(()=>monthStart(latest))
 const range={start,end:endExclusive}
 const billWindow=parseShanghaiRange(range,true)
 const [userID,setUserID]=useState('')
 const [tokenID,setTokenID]=useState('')
 const [channelID,setChannelID]=useState('')
 const [preflight,setPreflight]=useState<Obj|null>(null)
 const [job,setJob]=useState<Obj|null>(null)
 const [historyDetail,setHistoryDetail]=useState<Obj|null>(null)
 const [items,setItems]=useState<Obj[]>([])
 const [busy,setBusy]=useState(false)
 const [downloadingID,setDownloadingID]=useState<string|null>(null)
 const [confirm,setConfirm]=useState(false)
 const [previewJob,setPreviewJob]=useState<Obj|null>(null)
 const previewRef=useRef<Obj|null>(null)
 const generation=useRef(0)
 const alive=useRef(true)
 const [pinnedRequest,setPinnedRequest]=useState<Obj|null>(null)

 const request=useMemo(()=>({
  snapshot_id:snapshot.snapshot_id||'latest',
  start_date:start,
  end_date:billWindow?shanghaiDate(billWindow.end-1):'',
  ...(userID?{user_id:Number(userID)}:{}),
  ...(tokenID?{token_id:Number(tokenID)}:{}),
  ...(channelID?{channel_id:Number(channelID)}:{}),
 }),[snapshot.snapshot_id,start,billWindow?.end,userID,tokenID,channelID])

 async function load(signal?:AbortSignal){
  if(!embedActiveNow()||signal?.aborted)return
  try{
   const result=await api('/bills',{signal})
   if(!alive.current||signal?.aborted||!embedActiveNow())return
   const list:Obj[]=Array.isArray(result)?result:(result.items||[])
   setItems(list);const active=list.find(billActive)
   setJob(current=>active??(billActive(current)?list.find(item=>item.id===current?.id)??current:current))
  }catch(error:any){if(alive.current&&!signal?.aborted&&embedActiveNow())reportError(error.message||'账单列表加载失败')}
 }
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;generation.current++;releasePreview()}},[])
 useEffect(()=>{if(!active)return;const controller=new AbortController();void load(controller.signal);return()=>controller.abort()},[active,refreshToken])
 useEffect(()=>{
  if(active)return
  generation.current++;releasePreview();setBusy(false);setHistoryDetail(null)
  setPreviewJob(current=>current&&['queued','running','canceling'].includes(current.state)?null:current)
 },[active])

 useEffect(()=>{
  if(!active||!job?.id||!['pending','running'].includes(job.state))return
  const controller=new AbortController();let inflight=false
  const timer=setInterval(async()=>{
   if(inflight||controller.signal.aborted)return;inflight=true
   try{
    const next=await api('/bills/'+encodeURIComponent(job.id),{signal:controller.signal})
    if(controller.signal.aborted||!embedActiveNow())return
    setJob(next)
    if(!['pending','running'].includes(next.state)){clearInterval(timer);await load()}
   }catch(error:any){if(!controller.signal.aborted&&embedActiveNow())reportError(error.message||'账单状态读取失败')}finally{inflight=false}
  },2000)
  return()=>{controller.abort();clearInterval(timer)}
 },[active,job?.id,job?.state])

 function releasePreview(){
  const active=previewRef.current;previewRef.current=null
  if(active?.waiter_id)void post('/query-jobs/'+encodeURIComponent(active.id)+'/release',{waiter_id:active.waiter_id}).catch(()=>{})
 }
 function clearPreview(){
  generation.current++;releasePreview();setPreviewJob(null);setPreflight(null);setPinnedRequest(null);setConfirm(false);setBusy(false)
 }
 useEffect(()=>{
  if(!active||!previewJob?.id||!['queued','running','canceling'].includes(previewJob.state))return
  const ticket=generation.current
  let stopped=false,inflight=false
  const controller=new AbortController()
  const poll=async()=>{
   if(stopped||inflight)return;inflight=true
   try{
    const next=await api('/query-jobs/'+encodeURIComponent(previewJob.id)+'?waiter_id='+encodeURIComponent(previewJob.waiter_id||''),{signal:controller.signal})
    if(stopped||!alive.current||generation.current!==ticket)return
    setPreviewJob({...next,waiter_id:previewJob.waiter_id})
    if(next.state==='success'){setPreflight(next.result);setBusy(false);releasePreview();toast(next.result?.incomplete?'预览完成，存在覆盖缺口':'账单在线预览完成')}
    else if(['failed','canceled'].includes(next.state)){setBusy(false);releasePreview();reportError(next.error||'预览任务未完成')}
   }catch(e:any){if(!stopped&&alive.current&&generation.current===ticket){setBusy(false);setPreviewJob(null);releasePreview();reportError(e.message)}}
   finally{inflight=false}
  }
  const timer=setInterval(poll,1000);void poll()
  return()=>{stopped=true;controller.abort();clearInterval(timer)}
 },[active,previewJob?.id,previewJob?.state])
 async function runPreflight(){
  if(!billWindow){reportError('请选择有效账期');return}
  if(!userID&&!tokenID&&!channelID){reportError('请选择用户、令牌或渠道，不支持生成全量账单');return}
  if([userID,tokenID,channelID].some(v=>v&&!/^[1-9][0-9]*$/.test(v)||v&&!Number.isSafeInteger(Number(v)))){reportError('请输入有效的用户、令牌或渠道 ID，或从下拉选项选择名称');return}
  clearPreview();const ticket=generation.current;setBusy(true);setPinnedRequest({...request})
  try{
   const result=await post('/bills/preview',request)
   if(!alive.current||generation.current!==ticket){if(result.waiter_id)void post('/query-jobs/'+encodeURIComponent(result.id)+'/release',{waiter_id:result.waiter_id}).catch(()=>{});return}
   previewRef.current=result
   // A reused completed job has no waiter and still needs one GET to load
   // the retained immutable result.
   if(result.state==='success'){
    const done=await api('/query-jobs/'+encodeURIComponent(result.id))
    if(!alive.current||generation.current!==ticket)return
    setPreviewJob(done);setPreflight(done.result);setBusy(false);releasePreview()
   }else setPreviewJob(result)
  }catch(error:any){if(alive.current&&generation.current===ticket){setBusy(false);reportError(error.message||'账单预览失败')}}
 }
 async function createBill(){
  if(!canWrite||!preflight||!previewJob||!pinnedRequest||!confirm||busy)return
  setBusy(true)
  try{
   // 勾选框同时代表已核对预览；后端缺少 preview_confirmed 会拒绝创建。
   const result=await post('/bills',{...pinnedRequest,snapshot_id:preflight.snapshot_id,scope_hash:preflight.scope_hash,preview_job_id:previewJob.id,confirm:true,preview_confirmed:true})
   const next=result.job||result
   setJob(next?.scope?next:{...next,scope:pinnedRequest});setItems(current=>[next,...current.filter(item=>item.id!==next.id)]);setConfirm(false)
   toast(result.reused?'已复用已有账单任务':'账单任务已创建')
  }catch(error:any){reportError(error.message||'账单创建失败；预览过期或汇率已变更时请重新预览')}
  finally{setBusy(false)}
 }

 async function voidBill(id:string){
  if(!canWrite||busy||!await confirmAction({title:'确认作废账单',message:'作废后账单文件不可下载，但原始日志不会改变。',confirmLabel:'作废账单',danger:true,details:[{label:'账单 ID',value:id}]}))return
  setBusy(true)
  try{const next=await post('/bills/'+encodeURIComponent(id)+'/void',{});setJob(current=>current?.id===id?next:current);setHistoryDetail(current=>current?.id===id?next:current);await load();toast('账单已作废')}
  catch(error:any){reportError(error.message||'账单作废失败')}
  finally{setBusy(false)}
 }
 async function deleteBill(id:string){
  if(!canWrite||busy||!await confirmAction({title:'确认删除账单',message:'将删除这张账单记录及其导出文件。',confirmLabel:'删除账单',danger:true,details:[{label:'账单 ID',value:id}]}))return
  setBusy(true)
  try{await api('/bills/'+encodeURIComponent(id),{method:'DELETE'});if(job?.id===id)setJob(null);if(historyDetail?.id===id)setHistoryDetail(null);await load();toast('账单已删除')}
  catch(error:any){reportError(error.message||'账单删除失败')}
  finally{setBusy(false)}
 }

 async function recoverPublication(){
  if(embedded||!canWrite||!job?.id||busy)return
  setBusy(true)
  try{
   const next=await post('/bills/'+encodeURIComponent(job.id)+'/recover-publication',{})
   setJob(next);await load()
   toast('已提交发布回执校验，不会重新计算账单')
  }catch(e:any){reportError(e.message)}finally{setBusy(false)}
 }

 async function cancel(){
  if(!canWrite||!job?.id)return
  setBusy(true)
  try{
   const next=await post('/bills/'+encodeURIComponent(job.id)+'/cancel',{})
   setJob(next);await load()
   toast('已请求取消账单')
  }catch(error:any){reportError(error.message||'账单取消失败')}
  finally{setBusy(false)}
 }

 async function downloadArtifact(targetJob:Obj,artifact:Obj){
  if(!downloadFile||downloadingID)return
  setDownloadingID(artifact.id)
  try{
   await downloadFile(billArtifactPath(targetJob,artifact),artifact.name||artifact.id)
   toast('已开始下载 '+(artifact.name||artifact.id))
  }catch(error:any){reportError(error.message||'账单文件下载失败')}
  finally{setDownloadingID(current=>current===artifact.id?null:current)}
 }

 const history=items.filter(item=>!billActive(item))
 const visibleJob=historyDetail&&!billActive(historyDetail)?historyDetail:null
 return <div className='space-y-4'>
  <Panel title='账单范围' extra={!canWrite?<Badge tone='neutral'>只读（可预览 / 下载）</Badge>:undefined}>
   <div data-testid='bill-scope-filters' className='grid gap-4 p-5 sm:grid-cols-2 xl:grid-cols-[minmax(240px,1.1fr)_repeat(3,minmax(0,1fr))]'>
    <div className='min-w-0 space-y-1.5'><div className='text-xs font-medium text-muted'>账期</div><DateRangePicker value={range} dateOnly anchor={snapshot.data_as_of} onChange={v=>{setStart(v.start);setEndExclusive(v.end);clearPreview()}}/></div>
    <FilterCombobox field='user_id' label='用户' value={userID} onChange={v=>{setUserID(v);clearPreview()}} range={range} api={api} dateOnly idSuggestions/>
    <FilterCombobox field='token_id' label='令牌' value={tokenID} onChange={v=>{setTokenID(v);clearPreview()}} range={range} api={api} dateOnly idSuggestions/>
     <FilterCombobox field='channel_id' label='渠道' value={channelID} onChange={v=>{setChannelID(v);clearPreview()}} range={range} api={api} dateOnly idSuggestions/>
   </div>
   <div className='flex flex-wrap items-center justify-between gap-3 border-t border-line bg-slate-50 px-5 py-4'>
    <p className='text-xs text-muted'>快照：<span className='font-mono'>{snapshot.snapshot_id||'尚未同步'}</span> · 北京时间 · 结束日期不含在内 · 至少选一个用户、令牌或渠道</p>
    <div className='flex flex-wrap gap-2'><Btn primary onClick={runPreflight} disabled={busy||!snapshot.snapshot_id||!billWindow||(!userID&&!tokenID&&!channelID)}>在线预览</Btn>{previewJob&&['queued','running','canceling'].includes(previewJob.state)&&<Btn onClick={clearPreview}>取消预览</Btn>}</div>
   </div>
  </Panel>
  {previewJob&&['queued','running','canceling'].includes(previewJob.state)&&<Panel title='正在计算账单预览'><div className='p-5 text-sm text-muted'>{previewJob.phase} · {previewJob.done||0} / {previewJob.total||'待计算'} 天（后台任务，未生成文件）</div></Panel>}
  {preflight&&<Panel title='账单在线预览' extra={<Badge tone={preflight.incomplete?'warn':'good'}>{preflight.incomplete?'覆盖不完整':'覆盖完整'}</Badge>}>
   <div className='grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-4'>
    {[
     ['明细行数',preflight.rows],
     ['消费金额',preflight.consume_amount||'—'],
     ['退款金额',preflight.refund_amount||'—'],
     ['净消费金额',preflight.net_amount||'—'],
     ['数据新鲜度',String(preflight.freshness||0)+' 秒'],
     ['预估大小',displayQuota(preflight.estimate?.bytes)+' B'],
     ['预估耗时',String(preflight.estimate?.seconds||0)+' 秒'],
     ['覆盖状态',preflight.incomplete?'存在缺口':'完整'],
    ].map(([label,value])=><div key={label}><div className='text-xs text-muted'>{label}</div><div className='mt-1 font-medium num break-all'>{typeof value==='number'?displayQuota(value):value}</div></div>)}
   </div>
   <div className='space-y-4 border-t border-line p-5'>
    <p className='text-xs text-muted'>预览快照：<code>{preflight.snapshot_id}</code>。这里展示分组、模型、令牌和归属关系的汇总，生成文件前不会展示原始详单。</p>
    <BillPreviewTables preview={preflight}/>
    {!canWrite?<div className='rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-5 text-amber-900'>当前账号仅有账单查看权限；如需生成账单，请联系管理员授予账单中心写权限。</div>:<div className='flex flex-wrap items-center justify-between gap-3 rounded border border-line p-3'>
     <label className='flex items-start gap-2 text-sm'><input type='checkbox' checked={confirm} onChange={e=>setConfirm(e.target.checked)}/>{preflight.incomplete?'已核对覆盖缺口，明确接受仅导出已保留数据':'已核对账期、账单对象和金额，确认生成账单'}</label>
     <Btn primary disabled={busy||!confirm} onClick={createBill}>确认并生成账单</Btn>
    </div>}
   </div>
  </Panel>}
  {job&&<Panel title='当前账单任务' extra={<Badge tone={billTone(job.state)}>{billStates[job.state]||job.state}</Badge>}>
   <div className='flex flex-wrap items-center justify-between gap-3 p-5'>
    <div><div className='text-sm font-semibold'>{billSubject(job.scope)}</div><p className='mt-1 text-xs text-muted'>任务 <code>{job.id}</code> · {billPhases[job.phase]||job.phase||'—'} · {displayQuota(job.rows)} 行{job.current_date?' · '+job.current_date:''}{job.restarts>0?' · 已恢复 '+job.restarts+' 次':''}</p></div>
    {billActive(job)?(!canWrite?<Badge tone='neutral'>后台生成中（只读）</Badge>:<div className='flex flex-wrap gap-2'>{job.resume_version===1&&['publishing','publication_pending'].includes(job.phase)?(embedded?<Badge tone='neutral'>待恢复发布（独立站操作）</Badge>:<Btn primary onClick={recoverPublication} disabled={busy}>恢复发布</Btn>):<Btn danger onClick={cancel} disabled={busy||job.phase==='publishing'||job.phase==='canceling'}>取消任务</Btn>}</div>):<Btn onClick={()=>setHistoryDetail(job)}>查看账单详情</Btn>}
   </div>
   {job.error&&<p role='alert' className='border-t border-rose-200 bg-rose-50 px-5 py-3 text-sm text-rose-800'>{job.error==='BILL_PUBLICATION_RETRY_REQUIRED'?'成品发布尚未确认，请检查数据盘是否可写，再点击恢复发布。不会重新扫描或累计账单。':job.error}</p>}
  </Panel>}
  <Panel title='账单历史' extra={<Btn onClick={()=>void load()}>刷新</Btn>}>
   <div className='overflow-x-auto'><table className='min-w-[660px]'><thead><tr><th scope='col'>账期</th><th scope='col'>账单对象</th><th scope='col'>状态</th><th scope='col' className='text-right'>净消费（人民币）</th><th scope='col'>创建时间</th><th scope='col'>操作</th></tr></thead>
   <tbody>{history.map(item=><tr key={item.id} className='hover:bg-slate-50'>
    <td className='whitespace-nowrap'>{item.scope?.start_date} 至 {item.scope?.end_date}</td><td className='font-medium'>{billSubject(item.scope)}</td><td><Badge tone={billTone(item.state)}>{billStates[item.state]||item.state}</Badge></td><td className='text-right font-medium tabular-nums'>{billAmount(item)}</td><td className='whitespace-nowrap text-muted'>{billTime(item.created_at)}</td><td><Btn onClick={()=>setHistoryDetail(item)}>{billDownloadable(item)?'查看 / 下载':'查看'}</Btn></td>
   </tr>)}</tbody></table>{!history.length&&<p className='px-5 py-10 text-center text-muted'>暂无已结束的账单</p>}</div>
  </Panel>
  {visibleJob&&<Modal title='账单详情' onClose={()=>setHistoryDetail(null)}>
   <div className='space-y-4'>
    <section className='rounded-xl border border-line bg-slate-50 p-4 sm:p-5'>
     <div className='flex flex-wrap items-start justify-between gap-2'><div><p className='text-xs text-muted'>账单对象</p><h4 className='mt-1 text-base font-semibold'>{billSubject(visibleJob.scope)}</h4><p className='mt-1 text-sm text-muted'>{visibleJob.scope?.start_date} 至 {visibleJob.scope?.end_date}（含）</p></div><Badge tone={billTone(visibleJob.state)}>{billStates[visibleJob.state]||visibleJob.state}</Badge></div>
     <dl className='mt-4 grid gap-3 border-t border-line pt-3 text-sm sm:grid-cols-3'>
      <div><dt className='text-xs text-muted'>净消费（人民币）</dt><dd className='mt-1 text-lg font-semibold tabular-nums' title={'原始 quota：'+displayQuota(visibleJob.quota)}>{billAmount(visibleJob)}</dd></div>
      <div><dt className='text-xs text-muted'>明细行数</dt><dd className='mt-1 tabular-nums'>{displayQuota(visibleJob.rows)}</dd></div>
      <div><dt className='text-xs text-muted'>完成时间（北京时间）</dt><dd className='mt-1'>{billTime(visibleJob.finished_at)}</dd></div>
     </dl>
    </section>
    <dl className='grid gap-2 rounded-lg border border-line p-4 text-xs sm:grid-cols-2'><div className='min-w-0'><dt className='text-muted'>任务 ID</dt><dd className='mt-1 break-all font-mono'>{visibleJob.id}</dd></div><div className='min-w-0'><dt className='text-muted'>账单快照</dt><dd className='mt-1 break-all font-mono'>{visibleJob.scope?.snapshot_id||'—'}</dd></div></dl>
    {visibleJob.error&&<p role='alert' className='rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-800'>{visibleJob.error}</p>}
    {visibleJob.state==='succeeded'&&visibleJob.excel_warning&&<p role='status' className='rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-800'>Excel 生成未完成，完整 CSV ZIP 已生成，可正常下载对账。未发布部分 Excel 文件。</p>}
    {billDownloadable(visibleJob)&&<section className='space-y-3' aria-label='账单下载'>
     <h4 className='text-sm font-semibold'>账单成品</h4>
     <div className='grid gap-3 sm:grid-cols-2'>{visibleJob.artifacts.filter(billMainFile).map((artifact:Obj)=><div key={artifact.id} className='flex flex-wrap items-center justify-between gap-3 rounded-lg border border-line bg-slate-50 px-4 py-3'>
      <div className='min-w-0'><div className='text-sm font-semibold'>{artifact.kind==='excel'?'Excel 工作簿':'ZIP 完整归档'}</div><p className='mt-1 break-all text-xs text-muted'>{artifact.name||artifact.id} · {formatBytes(artifact.bytes)}</p></div>
      {embedded?<button type='button' disabled={!!downloadingID} aria-label={'下载 '+(artifact.name||artifact.id)} onClick={()=>void downloadArtifact(visibleJob,artifact)} className='rounded-md bg-accent px-3 py-2 text-sm font-medium text-white hover:underline disabled:opacity-50'>{downloadingID===artifact.id?'下载中…':artifact.kind==='excel'?'下载 Excel':'下载 ZIP'}</button>:<a href={billFileURL(visibleJob,artifact)} aria-label={'下载 '+(artifact.name||artifact.id)} className='rounded-md bg-accent px-3 py-2 text-sm font-medium text-white hover:underline'>{artifact.kind==='excel'?'下载 Excel':'下载 ZIP'}</a>}
     </div>)}</div>
     {visibleJob.artifacts.some((artifact:Obj)=>!billMainFile(artifact))&&<details className='rounded-lg border border-line text-sm'><summary className='cursor-pointer px-4 py-3 font-medium text-muted'>过程数据（CSV、清单等）</summary><ul className='divide-y divide-line border-t border-line'>
      {visibleJob.artifacts.filter((artifact:Obj)=>!billMainFile(artifact)).map((artifact:Obj)=><li key={artifact.id} className='flex flex-wrap items-center justify-between gap-2 px-4 py-2'><div className='min-w-0 break-all'>{artifact.name||artifact.id} <span className='text-xs text-muted'>{formatBytes(artifact.bytes)}</span></div>{embedded?<button type='button' disabled={!!downloadingID} className='shrink-0 text-accent hover:underline disabled:opacity-50' aria-label={'下载 '+(artifact.name||artifact.id)} onClick={()=>void downloadArtifact(visibleJob,artifact)}>{downloadingID===artifact.id?'下载中…':'下载'}</button>:<a className='shrink-0 text-accent hover:underline' href={billFileURL(visibleJob,artifact)} aria-label={'下载 '+(artifact.name||artifact.id)}>下载</a>}</li>)}
     </ul></details>}
    </section>}
    <div className='flex flex-wrap justify-between gap-2 border-t border-line pt-3'>{!canWrite?<span className='self-center text-xs text-muted'>当前账号没有账单作废或删除权限</span>:<div className='flex flex-wrap gap-2'>{visibleJob.state==='succeeded'&&<Btn danger onClick={()=>voidBill(visibleJob.id)} disabled={busy}>作废账单</Btn>}<Btn onClick={()=>deleteBill(visibleJob.id)} disabled={busy}>删除账单</Btn></div>}<Btn onClick={()=>setHistoryDetail(null)}>关闭</Btn></div>
   </div>
  </Modal>}
 </div>
}
