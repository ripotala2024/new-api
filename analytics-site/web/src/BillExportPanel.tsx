import {useEffect,useMemo,useState} from 'react'

type Obj=Record<string,any>

type Props={
 api:(path:string,opts?:RequestInit)=>Promise<any>
 post:(path:string,body:Obj)=>Promise<any>
 status:Obj
 Panel:any
 Btn:any
 Badge:any
 reportError:(message:string)=>void
 toast:(message:string)=>void
}

function shanghaiDate(epoch:number|undefined):string{
 const value=epoch&&epoch>0?epoch*1000:Date.now()
 return new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date(value))
}

function previousMonthStart(value:string):string{
 const date=new Date(value+'T00:00:00+08:00')
 const year=date.getUTCFullYear()
 const month=date.getUTCMonth()
 return new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date(Date.UTC(year,month-1,1,0,0,0)))
}
function previousMonthEnd(value:string):string{
 const date=new Date(value+'T00:00:00+08:00')
 const year=date.getUTCFullYear()
 const month=date.getUTCMonth()
 return new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date(Date.UTC(year,month,0,0,0,0)))
}

function displayQuota(value:any):string{
 const n=Number(value)
 return Number.isFinite(n)?n.toLocaleString('zh-CN'):'—'
}

export default function BillExportPanel({api,post,status,Panel,Btn,Badge,reportError,toast}:Props){
 const snapshot=status?.snapshot||{}
 const latest=shanghaiDate(snapshot.data_as_of)
 const [start,setStart]=useState(()=>previousMonthStart(latest))
 const [end,setEnd]=useState(()=>previousMonthEnd(latest))
 const [userID,setUserID]=useState('')
 const [tokenID,setTokenID]=useState('')
 const [group,setGroup]=useState('')
 const [preflight,setPreflight]=useState<Obj|null>(null)
 const [job,setJob]=useState<Obj|null>(null)
 const [items,setItems]=useState<Obj[]>([])
 const [busy,setBusy]=useState(false)
 const [confirm,setConfirm]=useState(false)

 const request=useMemo(()=>({
  snapshot_id:snapshot.snapshot_id||'latest',
  start_date:start,
  end_date:end,
  ...(userID?{user_id:Number(userID)}:{}),
  ...(tokenID?{token_id:Number(tokenID)}:{}),
  ...(group.trim()?{group:group.trim()}:{}),
 }),[snapshot.snapshot_id,start,end,userID,tokenID,group])

 async function load(){
  try{
   const result=await api('/bills')
   setItems(Array.isArray(result)?result:(result.items||[]))
  }catch(error:any){reportError(error.message||'账单列表加载失败')}
 }
 useEffect(()=>{void load()},[snapshot.snapshot_id])

 useEffect(()=>{
  if(!job?.id||!['pending','running'].includes(job.state))return
  const timer=setInterval(async()=>{
   try{
    const next=await api('/bills/'+encodeURIComponent(job.id))
    setJob(next)
    if(!['pending','running'].includes(next.state)){clearInterval(timer);await load()}
   }catch(error:any){reportError(error.message||'账单状态读取失败')}
  },2000)
  return()=>clearInterval(timer)
 },[job?.id,job?.state])

 async function runPreflight(){
  if(!start||!end){reportError('请选择账期');return}
  setBusy(true);setConfirm(false)
  try{
   const result=await post('/bills/preflight',request)
   setPreflight(result)
   toast(result.incomplete?'账单范围存在未覆盖数据，请确认后创建':'账单预检查完成')
  }catch(error:any){reportError(error.message||'账单预检查失败')}
  finally{setBusy(false)}
 }

 async function createBill(allowIncomplete=false){
  if(!preflight){await runPreflight();return}
  setBusy(true)
  try{
   const result=await post('/bills',{...request,scope_hash:preflight.scope_hash,confirm:allowIncomplete})
   const next=result.job||result
   setJob(next)
   setItems(current=>[next,...current.filter(item=>item.id!==next.id)])
   setConfirm(false)
   toast(result.reused?'已复用已有账单任务':'账单任务已创建')
  }catch(error:any){
   const payload=error?.response?.data
   if(payload?.preflight){setPreflight(payload.preflight);setConfirm(true)}
   reportError(error.message||'账单创建失败')
  }finally{setBusy(false)}
 }

 async function cancel(){
  if(!job?.id)return
  setBusy(true)
  try{
   const next=await post('/bills/'+encodeURIComponent(job.id)+'/cancel',{})
   setJob(next)
   toast('已请求取消账单')
  }catch(error:any){reportError(error.message||'账单取消失败')}
  finally{setBusy(false)}
 }

 return <div className='space-y-4'>
  <Panel title='账单范围'>
   <div className='grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-5'>
    {[
     ['开始日期',start,setStart],
     ['结束日期',end,setEnd],
    ].map(([label,value,setter]:any)=><label key={label} className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>{label}</span><input type='date' value={value} onChange={e=>{setter(e.target.value);setPreflight(null)}} className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>)}
    <label className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>用户 ID</span><input inputMode='numeric' value={userID} onChange={e=>{setUserID(e.target.value);setPreflight(null)}} placeholder='可选' className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>
    <label className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>令牌 ID</span><input inputMode='numeric' value={tokenID} onChange={e=>{setTokenID(e.target.value);setPreflight(null)}} placeholder='可选' className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>
    <label className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>分组</span><input value={group} onChange={e=>{setGroup(e.target.value);setPreflight(null)}} placeholder='可选' className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>
   </div>
   <div className='flex flex-wrap items-center justify-between gap-3 border-t border-line bg-slate-50 px-5 py-4'>
    <p className='text-xs text-muted'>快照：<span className='font-mono'>{snapshot.snapshot_id||'尚未同步'}</span> · 北京时间 · 左闭右开</p>
    <div className='flex flex-wrap gap-2'><Btn onClick={runPreflight} disabled={busy||!snapshot.snapshot_id}>预检查</Btn><Btn primary onClick={()=>createBill(confirm)} disabled={busy||!preflight||Boolean(preflight.incomplete)}>创建账单</Btn></div>
   </div>
  </Panel>
  {preflight&&<Panel title='预检查结果' extra={<Badge tone={preflight.incomplete?'warn':'good'}>{preflight.incomplete?'需要确认':'可直接创建'}</Badge>}>
   <div className='grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-4'>
    {[
     ['明细行数',preflight.rows],
     ['消费 quota',preflight.consume],
     ['退款 quota',preflight.refund],
     ['净消费 quota',preflight.net],
     ['数据新鲜度',String(preflight.freshness||0)+' 秒'],
     ['预估大小',displayQuota(preflight.estimate?.bytes)+' B'],
     ['预估耗时',String(preflight.estimate?.seconds||0)+' 秒'],
     ['覆盖状态',preflight.incomplete?'存在缺口':'完整'],
    ].map(([label,value])=><div key={label}><div className='text-xs text-muted'>{label}</div><div className='mt-1 font-medium num break-all'>{typeof value==='number'?displayQuota(value):value}</div></div>)}
   </div>
   {preflight.incomplete&&<div className='flex flex-wrap items-center justify-between gap-3 border-t border-amber-200 bg-amber-50 px-5 py-4 text-sm text-amber-900'><span>账期超出当前快照覆盖范围，仍要导出当前已保留数据吗？</span><Btn onClick={()=>{setConfirm(true);void createBill(true)}} disabled={busy}>确认并创建</Btn></div>}
  </Panel>}
  {job&&<Panel title='当前账单任务' extra={<Badge tone={job.state==='succeeded'?'good':job.state==='failed'?'bad':job.state==='canceled'?'warn':'neutral'}>{job.state}</Badge>}>
   <div className='grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-4'><div><div className='text-xs text-muted'>任务 ID</div><div className='mt-1 break-all font-mono text-xs'>{job.id}</div></div><div><div className='text-xs text-muted'>阶段</div><div className='mt-1'>{job.phase||'—'}</div></div><div><div className='text-xs text-muted'>行数</div><div className='mt-1 num'>{displayQuota(job.rows)}</div></div><div><div className='text-xs text-muted'>额度</div><div className='mt-1 num'>{displayQuota(job.quota)}</div></div></div>
   {job.error&&<div className='border-t border-rose-200 bg-rose-50 px-5 py-3 text-sm text-rose-800'>{job.error}</div>}
   {['pending','running'].includes(job.state)&&<div className='border-t border-line px-5 py-3'><Btn danger onClick={cancel} disabled={busy}>取消任务</Btn></div>}
   {job.artifacts?.length>0&&<div className='border-t border-line p-5'><div className='mb-2 text-xs font-medium text-muted'>已发布文件</div><div className='grid gap-2'>{job.artifacts.map((artifact:Obj)=><a key={artifact.id} href={'/api/analytics/v1/bills/'+encodeURIComponent(job.id)+'/artifacts/'+encodeURIComponent(artifact.id)} className='text-accent hover:underline'>{artifact.name||artifact.id}</a>)}</div></div>}
  </Panel>}
  <Panel title='账单历史' extra={<Btn onClick={()=>void load()}>刷新</Btn>}><div className='overflow-auto'><table><thead><tr><th>账期</th><th>状态</th><th>行数</th><th>净消费 quota</th><th>创建时间</th></tr></thead><tbody>{items.map(item=><tr key={item.id}><td>{item.scope?.start_date} — {item.scope?.end_date}</td><td>{item.state}</td><td className='num'>{displayQuota(item.rows)}</td><td className='num'>{displayQuota(item.quota)}</td><td className='num'>{item.created_at?new Date(item.created_at*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'}</td></tr>)}</tbody></table>{!items.length&&<div className='px-5 py-10 text-center text-muted'>暂无账单</div>}</div></Panel>
 </div>
}
