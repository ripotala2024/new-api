import {useEffect,useMemo,useRef,useState} from 'react'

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
 const [year,month]=value.split('-').map(Number)
 return new Date(Date.UTC(year,month-2,1)).toISOString().slice(0,10)
}
function previousMonthEnd(value:string):string{
 const [year,month]=value.split('-').map(Number)
 return new Date(Date.UTC(year,month-1,0)).toISOString().slice(0,10)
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
 const [previewJob,setPreviewJob]=useState<Obj|null>(null)
 const previewRef=useRef<Obj|null>(null)
 const generation=useRef(0)
 const alive=useRef(true)
 const [pinnedRequest,setPinnedRequest]=useState<Obj|null>(null)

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
 useEffect(()=>{alive.current=true;void load();return()=>{alive.current=false;generation.current++;releasePreview()}},[])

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

 function releasePreview(){
  const active=previewRef.current;previewRef.current=null
  if(active?.waiter_id)void post('/query-jobs/'+encodeURIComponent(active.id)+'/release',{waiter_id:active.waiter_id}).catch(()=>{})
 }
 function clearPreview(){
  generation.current++;releasePreview();setPreviewJob(null);setPreflight(null);setPinnedRequest(null);setConfirm(false);setBusy(false)
 }
 useEffect(()=>{
  if(!previewJob?.id||!['queued','running','canceling'].includes(previewJob.state))return
  const ticket=generation.current
  let stopped=false,inflight=false
  const poll=async()=>{
   if(stopped||inflight)return;inflight=true
   try{
    const next=await api('/query-jobs/'+encodeURIComponent(previewJob.id)+'?waiter_id='+encodeURIComponent(previewJob.waiter_id||''))
    if(stopped||!alive.current||generation.current!==ticket)return
    setPreviewJob({...next,waiter_id:previewJob.waiter_id})
    if(next.state==='success'){setPreflight(next.result);setBusy(false);releasePreview();toast(next.result?.incomplete?'预览完成，存在覆盖缺口':'账单在线预览完成')}
    else if(['failed','canceled'].includes(next.state)){setBusy(false);releasePreview();reportError(next.error||'预览任务未完成')}
   }catch(e:any){if(!stopped&&alive.current&&generation.current===ticket){setBusy(false);setPreviewJob(null);releasePreview();reportError(e.message)}}
   finally{inflight=false}
  }
  const timer=setInterval(poll,1000);void poll()
  return()=>{stopped=true;clearInterval(timer)}
 },[previewJob?.id,previewJob?.state])
 async function runPreflight(){
  if(!start||!end||start>end){reportError('请选择有效账期');return}
  if([userID,tokenID].some(v=>v&&!/^[1-9][0-9]*$/.test(v)||v&&!Number.isSafeInteger(Number(v)))){reportError('用户及令牌 ID 必须为有效正整数');return}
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
  if(!preflight||!previewJob||!pinnedRequest||!confirm||busy)return
  setBusy(true)
  try{
   // 勾选框同时代表已核对预览；后端缺少 preview_confirmed 会拒绝创建。
   const result=await post('/bills',{...pinnedRequest,snapshot_id:preflight.snapshot_id,scope_hash:preflight.scope_hash,preview_job_id:previewJob.id,confirm:true,preview_confirmed:true})
   const next=result.job||result
   setJob(next);setItems(current=>[next,...current.filter(item=>item.id!==next.id)]);setConfirm(false)
   toast(result.reused?'已复用已有账单任务':'账单任务已创建')
  }catch(error:any){reportError(error.message||'账单创建失败；预览过期或汇率已变更时请重新预览')}
  finally{setBusy(false)}
 }

 async function voidBill(id:string){
  if(!window.confirm('确认作废这张账单？作废后文件不可下载，但原始日志不会改变。'))return
  setBusy(true)
  try{const next=await post('/bills/'+encodeURIComponent(id)+'/void',{});setJob(next);await load();toast('账单已作废')}
  catch(error:any){reportError(error.message||'账单作废失败')}
  finally{setBusy(false)}
 }
 async function deleteBill(id:string){
  if(!window.confirm('确认删除这张账单记录及其导出文件？'))return
  setBusy(true)
  try{await api('/bills/'+encodeURIComponent(id),{method:'DELETE'});if(job?.id===id)setJob(null);await load();toast('账单已删除')}
  catch(error:any){reportError(error.message||'账单删除失败')}
  finally{setBusy(false)}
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
    ].map(([label,value,setter]:any)=><label key={label} className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>{label}</span><input type='date' value={value} onChange={e=>{setter(e.target.value);clearPreview()}} className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>)}
    <label className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>用户 ID</span><input inputMode='numeric' value={userID} onChange={e=>{setUserID(e.target.value);clearPreview()}} placeholder='可选' className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>
    <label className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>令牌 ID</span><input inputMode='numeric' value={tokenID} onChange={e=>{setTokenID(e.target.value);clearPreview()}} placeholder='可选' className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>
    <label className='flex flex-col gap-1.5'><span className='text-xs font-medium text-muted'>分组</span><input value={group} onChange={e=>{setGroup(e.target.value);clearPreview()}} placeholder='可选' className='rounded-lg border border-line bg-white px-3 py-2.5 text-sm'/></label>
   </div>
   <div className='flex flex-wrap items-center justify-between gap-3 border-t border-line bg-slate-50 px-5 py-4'>
    <p className='text-xs text-muted'>快照：<span className='font-mono'>{snapshot.snapshot_id||'尚未同步'}</span> · 北京时间 · 左闭右开</p>
    <div className='flex flex-wrap gap-2'><Btn primary onClick={runPreflight} disabled={busy||!snapshot.snapshot_id}>在线预览</Btn>{previewJob&&['queued','running','canceling'].includes(previewJob.state)&&<Btn onClick={clearPreview}>取消预览</Btn>}</div>
   </div>
  </Panel>
  {previewJob&&['queued','running','canceling'].includes(previewJob.state)&&<Panel title='正在计算账单预览'><div className='p-5 text-sm text-muted'>{previewJob.phase} · {previewJob.done||0} / {previewJob.total||'待计算'} 天（后台任务，未生成文件）</div></Panel>}
  {preflight&&<Panel title='账单在线预览' extra={<Badge tone={preflight.incomplete?'warn':'good'}>{preflight.incomplete?'覆盖不完整':'覆盖完整'}</Badge>}>
   <div className='grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-4'>
    {[
     ['明细行数',preflight.rows],
     ['消费 quota',preflight.consume],
     ['退款 quota',preflight.refund],
     ['净消费 quota',preflight.net],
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
    <section className='space-y-2'>
     <h4 className='text-sm font-semibold'>分组金额统计</h4>
     <div className='overflow-auto'><table><thead><tr><th>分组</th><th>行数</th><th>消费 quota</th><th>退款 quota</th><th>净消费 quota</th></tr></thead><tbody>{(preflight.groups||[]).map((item:Obj)=><tr key={'group-'+item.name}><td>{item.name||'未分组'}</td><td className='num'>{displayQuota(item.rows)}</td><td className='num'>{displayQuota(item.consume)}</td><td className='num'>{displayQuota(item.refund)}</td><td className='num'>{displayQuota(item.net)}</td></tr>)}</tbody></table>{!(preflight.groups||[]).length&&<div className='p-4 text-center text-muted'>暂无分组数据</div>}</div>
    </section>
    <section className='space-y-2'>
     <h4 className='text-sm font-semibold'>分组模型明细</h4>
     <div className='overflow-auto'><table><thead><tr><th>分组</th><th>模型</th><th>行数</th><th>输入 Token</th><th>输出 Token</th><th>缓存读取</th><th>缓存创建</th><th>消费 quota</th><th>退款 quota</th></tr></thead><tbody>{(preflight.groups||[]).flatMap((group:Obj)=>(group.models||[]).map((model:Obj)=><tr key={'group-model-'+group.name+'-'+model.name}><td>{group.name||'未分组'}</td><td>{model.name||'未记录模型'}</td>{['rows','prompt_tokens','completion_tokens','cache_tokens','cache_creation_tokens','consume','refund'].map(k=><td key={k} className='num'>{displayQuota(model[k])}</td>)}</tr>))}</tbody></table>{!(preflight.groups||[]).some((item:Obj)=>(item.models||[]).length)&&<div className='p-4 text-center text-muted'>暂无分组模型明细</div>}</div>
    </section>
    <section className='space-y-2'>
     <h4 className='text-sm font-semibold'>令牌消费统计</h4>
     <div className='overflow-auto'><table><thead><tr><th>用户 ID</th><th>令牌 ID</th><th>令牌名称</th><th>归属分组</th><th>行数</th><th>消费 quota</th><th>退款 quota</th><th>净消费 quota</th></tr></thead><tbody>{(preflight.tokens||[]).map((item:Obj)=><tr key={'token-'+item.user_id+'-'+item.token_id}><td className='num'>{displayQuota(item.user_id)}</td><td className='num'>{displayQuota(item.token_id)}</td><td>{item.name||item.token_name||'未关联令牌'}</td><td>{item.group||item.group_name||(item.groups||[]).map((group:Obj)=>group.name).filter(Boolean).join('、')||'—'}</td><td className='num'>{displayQuota(item.rows)}</td><td className='num'>{displayQuota(item.consume)}</td><td className='num'>{displayQuota(item.refund)}</td><td className='num'>{displayQuota(item.net)}</td></tr>)}</tbody></table>{!(preflight.tokens||[]).length&&<div className='p-4 text-center text-muted'>暂无令牌数据</div>}</div>
    </section>
    <section className='space-y-2'>
     <h4 className='text-sm font-semibold'>令牌模型明细</h4>
     <div className='overflow-auto'><table><thead><tr><th>令牌</th><th>归属分组</th><th>模型</th><th>行数</th><th>消费 quota</th><th>退款 quota</th><th>净消费 quota</th></tr></thead><tbody>{(preflight.tokens||[]).flatMap((token:Obj)=>(token.models||[]).map((model:Obj)=><tr key={'token-model-'+token.token_id+'-'+(model.group||'')+'-'+model.name}><td>{token.name||token.token_name||String(token.token_id||'未关联令牌')}</td><td>{model.group||model.group_name||token.group||token.group_name||'—'}</td><td>{model.name||'未记录模型'}</td><td className='num'>{displayQuota(model.rows)}</td><td className='num'>{displayQuota(model.consume)}</td><td className='num'>{displayQuota(model.refund)}</td><td className='num'>{displayQuota(model.net)}</td></tr>))}</tbody></table>{!(preflight.tokens||[]).some((item:Obj)=>(item.models||[]).length)&&<div className='p-4 text-center text-muted'>暂无令牌模型明细</div>}</div>
    </section>
    <div className='flex flex-wrap items-center justify-between gap-3 rounded border border-line p-3'>
     <label className='flex items-start gap-2 text-sm'><input type='checkbox' checked={confirm} onChange={e=>setConfirm(e.target.checked)}/>{preflight.incomplete?'已核对覆盖缺口，明确接受仅导出已保留数据':'已核对账期、客户和金额，确认生成账单'}</label>
     <Btn primary disabled={busy||!confirm} onClick={createBill}>确认并生成账单</Btn>
    </div>
   </div>
  </Panel>}
  {job&&<Panel title='当前账单任务' extra={<Badge tone={job.state==='succeeded'?'good':job.state==='failed'?'bad':job.state==='voided'?'warn':job.state==='canceled'?'warn':'neutral'}>{job.state}</Badge>}>
   <div className='grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-4'><div><div className='text-xs text-muted'>任务 ID</div><div className='mt-1 break-all font-mono text-xs'>{job.id}</div></div><div><div className='text-xs text-muted'>阶段</div><div className='mt-1'>{job.phase||'—'}</div></div><div><div className='text-xs text-muted'>行数</div><div className='mt-1 num'>{displayQuota(job.rows)}</div></div><div><div className='text-xs text-muted'>额度</div><div className='mt-1 num'>{displayQuota(job.quota)}</div></div></div>
   {job.error&&<div className='border-t border-rose-200 bg-rose-50 px-5 py-3 text-sm text-rose-800'>{job.error}</div>}
   {['pending','running'].includes(job.state)&&<div className='border-t border-line px-5 py-3'><Btn danger onClick={cancel} disabled={busy}>取消任务</Btn></div>}
   {job.state==='succeeded'&&job.preview_confirmed&&job.artifacts?.length>0&&<div className='border-t border-line p-5'><div className='mb-2 text-xs font-medium text-muted'>预览已确认，已发布文件</div><div className='grid gap-2'>{job.artifacts.map((artifact:Obj)=><a key={artifact.id} href={'/api/analytics/v1/bills/'+encodeURIComponent(job.id)+'/artifacts/'+encodeURIComponent(artifact.id)} className='text-accent hover:underline'>{artifact.kind==='excel'?'下载 Excel · '+artifact.name:artifact.kind==='archive'?'下载完整归档 · '+artifact.name:'下载 · '+(artifact.name||artifact.id)}</a>)}</div></div>}
   {['succeeded','failed','canceled'].includes(job.state)&&<div className='flex flex-wrap gap-2 border-t border-line px-5 py-3'><Btn danger onClick={()=>voidBill(job.id)} disabled={busy||job.state==='voided'}>作废账单</Btn><Btn onClick={()=>deleteBill(job.id)} disabled={busy}>删除账单</Btn></div>}
  </Panel>}
  <Panel title='账单历史' extra={<Btn onClick={()=>void load()}>刷新</Btn>}><div className='overflow-auto'><table><thead><tr><th>账期</th><th>状态</th><th>行数</th><th>净消费 quota</th><th>创建时间</th><th>操作</th></tr></thead><tbody>{items.map(item=><tr key={item.id}><td>{item.scope?.start_date} — {item.scope?.end_date}</td><td>{item.state}</td><td className='num'>{displayQuota(item.rows)}</td><td className='num'>{displayQuota(item.quota)}</td><td className='num'>{item.created_at?new Date(item.created_at*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'}</td><td><Btn onClick={()=>setJob(item)}>查看 / 下载</Btn></td></tr>)}</tbody></table>{!items.length&&<div className='px-5 py-10 text-center text-muted'>暂无账单</div>}</div></Panel>
 </div>
}
