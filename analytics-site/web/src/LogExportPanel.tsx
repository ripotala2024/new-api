import {useEffect,useState} from 'react'
import {useConfirm} from './ConfirmDialog'
import {formatBytes} from './ResourceDiagnostics'

type Obj=Record<string,any>
const active=(j:Obj)=>['queued','running','canceling'].includes(j.state)
const stateNames:Obj={queued:'排队中',running:'生成中',canceling:'取消中',succeeded:'已完成',failed:'失败',canceled:'已取消'}
const phaseNames:Obj={queued:'等待计算资源',recovering:'恢复原快照及已完成分片',scanning:'读取快照并执行分片计算',writing:'归并明细并生成文件',finalizing:'校验并发布文件',canceling:'等待取消',done:'已结束'}
const errors:Obj={LOG_EXPORT_INTERRUPTED:'任务不满足自动恢复条件，请重新提交。',LOG_EXPORT_SNAPSHOT_UNAVAILABLE:'原快照已不可用或校验失败，未切换到其他快照。',LOG_EXPORT_CHECKPOINT_INVALID:'导出检查点校验失败，请重新提交。',LOG_EXPORT_CANCELED:'任务已取消。',LOG_EXPORT_TIMEOUT:'导出任务达到后台运行时限。',LOG_EXPORT_JOURNAL_FAILED:'任务记录无法可靠保存，请检查数据卷。',EXPORT_BUDGET_OR_QUERY_FAILED:'导出失败，请检查计算资源、磁盘空间或查询范围。'}
const date=(s:number)=>s?new Date(s*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'

export default function LogExportPanel({query,enabled,api,post,Panel,Btn,Badge,toast,reportError}:any){
 const [jobs,setJobs]=useState<Obj[]>([]),[error,setError]=useState(''),[busy,setBusy]=useState(false),[refresh,setRefresh]=useState(0)
 const confirm=useConfirm()
 useEffect(()=>{
  let disposed=false,timer:ReturnType<typeof setTimeout>|undefined
  const controller=new AbortController()
  async function poll(){
   try{
    const next=await api('/log-exports',{signal:controller.signal,cache:'no-store'})
    if(!disposed){setJobs(Array.isArray(next)?next:[]);setError('')}
   }catch(e:any){
    if(!disposed&&!controller.signal.aborted){setError(e.message);if(e.status===401)reportError(e.message)}
   }finally{if(!disposed)timer=setTimeout(poll,3000)}
  }
  void poll()
  return()=>{disposed=true;controller.abort();if(timer)clearTimeout(timer)}
 },[refresh])
 async function start(){
  if(!enabled||!query?.query_id||busy)return
  setBusy(true)
  try{
   const job=await post('/log-exports',{query_id:query.query_id})
   setJobs(old=>[job,...old.filter(j=>j.id!==job.id)])
   toast('已提交后台导出，可继续查询或离开本页')
   setRefresh(v=>v+1)
  }catch(e:any){reportError(e.message)}
  finally{setBusy(false)}
 }
 async function action(job:Obj,remove=false){
  if(busy)return
  if(!await confirm({title:remove?'删除导出记录':'取消日志导出',message:remove?'将删除此导出文件和任务记录，不影响原始日志。':'正在生成的文件不会发布，可以重新提交导出。',confirmLabel:remove?'删除':'取消任务',danger:true}))return
  setBusy(true)
  try{
   const path='/log-exports/'+encodeURIComponent(job.id)
   if(remove){await api(path,{method:'DELETE'});setJobs(old=>old.filter(j=>j.id!==job.id))}
   else{const updated=await post(path+'/cancel',{});setJobs(old=>old.map(j=>j.id===job.id?updated:j))}
   setRefresh(v=>v+1)
  }catch(e:any){reportError(e.message)}
  finally{setBusy(false)}
 }
 return <Panel title="日志导出任务" extra={<div className="flex flex-wrap gap-2"><Btn icon="refresh" onClick={()=>setRefresh(v=>v+1)}>刷新任务</Btn><Btn primary icon="download" disabled={!enabled||busy||jobs.some(active)} onClick={()=>void start()}>CSV 导出</Btn></div>}>
  <div data-testid="log-export-jobs" className="space-y-3 p-4 text-sm">
   <p className="text-xs leading-5 text-muted">按已执行查询的快照和筛选条件生成。一次运行一个后台任务，页面刷新或切换不会取消任务；较大的结果自动打包 ZIP。文件保留 24 小时。符合条件的任务在服务重启后自动复用已完成的计算分片。</p>
   {error&&<p role="alert" className="text-rose-700">{error}</p>}
   {!jobs.length&&!error&&<p className="py-3 text-center text-muted">暂无日志导出任务</p>}
   {jobs.map(j=><article key={j.id} className="rounded-lg border border-line p-3">
    <div className="flex flex-wrap items-center justify-between gap-2"><div className="flex flex-wrap items-center gap-2"><Badge tone={j.state==='succeeded'?'good':j.state==='failed'?'bad':active(j)?'warn':'neutral'}>{stateNames[j.state]||j.state}</Badge><span className="font-medium">{date(j.created_at)}</span><span className="text-xs text-muted">{phaseNames[j.phase]||j.phase}{j.restarts>0?' · 已恢复 '+j.restarts+' 次':''}</span></div><span className="break-all font-mono text-[11px] text-muted">{j.id}</span></div>
    <p className="mt-2 break-all text-xs text-muted">{date(j.query?.start)} — {date(j.query?.end_exclusive)} · 快照 {j.query?.snapshot_id||'—'}</p>
    {Object.keys(j.query?.filters||{}).length>0&&<p className="mt-1 break-all text-xs text-muted">筛选：{Object.entries(j.query.filters).map(([k,v])=>k+'='+String(v)).join(' · ')}</p>}
    <div className="mt-3 flex flex-wrap items-center justify-between gap-2"><div><span className="font-medium">{Number(j.rows||0).toLocaleString('zh-CN')} 行</span>{j.state==='succeeded'&&<span className="ml-2 text-muted">{formatBytes(j.bytes)} · 到期 {date(j.expires_at)}</span>}</div><div className="flex flex-wrap items-center gap-2">
     {j.state==='succeeded'&&j.expires_at>Date.now()/1000&&<a className="rounded-lg bg-accent px-3 py-2 font-medium text-white" href={'/api/analytics/v1/log-exports/'+encodeURIComponent(j.id)+'/download'} download={j.name}>下载 {j.name?.endsWith('.zip')?'ZIP':'CSV'}</a>}
     {active(j)?<Btn disabled={busy||j.state==='canceling'} onClick={()=>void action(j)}>取消</Btn>:<Btn danger disabled={busy} onClick={()=>void action(j,true)}>删除</Btn>}
    </div></div>
    {j.error&&<p className="mt-2 text-xs text-rose-700">{errors[j.error]||j.error}</p>}
   </article>)}
  </div>
 </Panel>
}
