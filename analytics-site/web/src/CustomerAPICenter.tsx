import {useEffect,useRef,useState} from 'react'

type Entry={key:string;label:string;path:string;auth:string;fields:{key:string;label:string;hint:string;options?:string[];initial?:string}[];contract:string;example:string;config:string}
const entries:Entry[]=[
 {key:'ranking',label:'个人分类排行',path:'/api/log/self/ranking',auth:'New API 用户访问令牌；仅返回该用户自己的排行。',fields:[
 {key:'scope',label:'排行维度（必填）',options:['token','group','model'],initial:'model',hint:'token=令牌，group=分组，model=模型'},
 {key:'period',label:'时间范围',options:['today','week','month','last7','last30','last90','last180','all','custom'],initial:'today',hint:'默认当天；分页模式不使用 period'},
 {key:'start_date',label:'开始日期',hint:'YYYY-MM-DD 或 YYYY-MM-DD HH:mm:ss'},
 {key:'end_date',label:'结束日期',hint:'custom 日期为含当天；分页只允许一个自然日'},
 {key:'limit',label:'返回条数（非分页）',options:['50','100','200','0'],initial:'50',hint:'0=不限，仍受响应资源限制'},
 {key:'page',label:'页码',hint:'正整数启用分页，必填起止日期'},
 {key:'page_size',label:'每页条数',hint:'默认50，最大100'},
 {key:'include_models',label:'令牌下钻',options:['false','true'],initial:'false',hint:'仅 scope=token 有效'}],
 contract:'HTTP 200 可包含 success=false。成功 data 为排行数组；分页模式附 pagination（page、page_size、total、total_pages）。排行项含 id/name、quota、prompt_tokens、completion_tokens、cache_tokens、request_count 等；token 模型明细为 model_details。时间覆盖或请求身份不完整时拒绝返回误导结果。',
 example:'{"success":true,"data":[]}',config:'ANALYTICS_SELF_RANKING_ENABLED=1；ANALYTICS_SELF_RANKING_ACK、AUTH_ORIGIN、SOURCE_FROM 等须按兼容验收设置。见运行配置 → 对客 API / 部署环境。'},
 {key:'log_detail',label:'Request ID 日志详情',path:'/api/log/',auth:'New API 管理员访问令牌（role≥10），不是 Portal 登录密码。',fields:[
 {key:'request_id',label:'Request ID',hint:'与 upstream_request_id 至少填一个'},
 {key:'upstream_request_id',label:'上游 Request ID',hint:'精确匹配'},
 {key:'start_timestamp',label:'开始 Unix 秒',hint:'可选，含起始秒'},
 {key:'end_timestamp',label:'结束 Unix 秒',hint:'可选，含结束秒'},
 {key:'p',label:'页码',initial:'1',hint:'默认1'},
 {key:'page_size',label:'每页条数',initial:'10',hint:'最大100'},
 {key:'type',label:'日志类型',hint:'0=全部，2=消费，5=错误，6=退款'},
 {key:'username',label:'用户名',hint:'可选过滤'},
 {key:'token_name',label:'令牌名称',hint:'可选过滤'},
 {key:'model_name',label:'模型名称',hint:'可选过滤'},
 {key:'channel',label:'渠道 ID',hint:'可选过滤'},
 {key:'group',label:'分组',hint:'可选过滤'},
 {key:'ip',label:'IP',hint:'可选过滤'},
 {key:'stream_status',label:'流状态',hint:'沿用原日志过滤契约'}],
 contract:'成功返回 success/message/data，data 内含 page、page_size、total、items。content/other 仅保留仓库中脱敏且允许的内容；历史原始身份缺失会拒绝匹配。不是任意日志列表代理。',
 example:'{"success":true,"message":"","data":{"page":1,"page_size":10,"total":0,"items":[]}}',config:'ANALYTICS_LOG_COMPAT_ENABLED=1；LOG_COMPAT_ACK、AUTH_ORIGIN、SOURCE_FROM 等须按脱敏兼容验收设置。见运行配置 → 对客 API / 部署环境。'}
]
const initial=(e:Entry)=>Object.fromEntries(e.fields.map(f=>[f.key,f.initial||'']))
const fmt=(v:any)=>v==null?'—':Number(v).toLocaleString('zh-CN',{maximumFractionDigits:1})
export default function CustomerAPICenter({api,Panel,Btn,Badge,toast}:any){
 const [key,setKey]=useState('ranking'),[values,setValues]=useState<Record<string,string>>(initial(entries[0])),[uid,setUID]=useState(''),[token,setToken]=useState('')
 const [status,setStatus]=useState<any>(null),[result,setResult]=useState<any>(null),[error,setError]=useState(''),[busy,setBusy]=useState(false)
 const request=useRef<AbortController|null>(null)
 const entry=entries.find(e=>e.key===key)!
 async function refresh(){try{setStatus(await api('/admin/customer-api'))}catch(e:any){setError(e.message)}}
 useEffect(()=>{void refresh();return()=>request.current?.abort()},[])
 const enabled=status?.[key]?.enabled===true
 const params=new URLSearchParams()
 entry.fields.forEach(f=>{if(values[f.key]?.trim())params.set(f.key,values[f.key].trim())})
 const url=entry.path+'?'+params.toString()
 function change(e:Entry){request.current?.abort();request.current=null;setKey(e.key);setValues(initial(e));setToken('');setResult(null);setError('');setBusy(false)}
 async function run(){
  if(busy||!enabled||window.location.protocol!=='https:'||!window.isSecureContext||!/^[1-9][0-9]*$/.test(uid)||!token.trim())return
  if(key==='log_detail'&&!values.request_id?.trim()&&!values.upstream_request_id?.trim()){setError('至少填写一个 Request ID');return}
  const ctrl=new AbortController();request.current=ctrl;setBusy(true);setResult(null);setError('')
  const authorization=token.trim();setToken('')
  const start=performance.now()
  const timeout=setTimeout(()=>ctrl.abort(),70000)
  try{
   // Exact same-origin public route. Do not forward the Portal cookie,
   // allow arbitrary URLs, follow redirects or persist credentials.
   const res=await fetch(url,{method:'GET',credentials:'omit',redirect:'error',cache:'no-store',signal:ctrl.signal,headers:{Authorization:authorization,'New-Api-User':uid,'Accept':'application/json'}})
   const body=await res.text()
   if(request.current!==ctrl)return
   if(body.length>2*1024*1024)throw Error('响应超过调试显示上限')
   let parsed:any;try{parsed=JSON.parse(body)}catch{parsed=body}
   setResult({http:res.status,ms:Math.round(performance.now()-start),snapshot:res.headers.get('X-Analytics-Snapshot'),asOf:res.headers.get('X-Analytics-Data-As-Of'),redacted:res.headers.get('X-Analytics-Log-Detail'),body:parsed})
  }catch(e:any){if(request.current===ctrl)setError(e.name==='AbortError'?'调试请求已取消或超时':e.message)}
  finally{clearTimeout(timeout);if(request.current===ctrl){request.current=null;setBusy(false);void refresh()}}
 }
 return <div className="space-y-4">
  <Panel title="对客 API 服务" extra={<Btn onClick={refresh}>刷新运行状态</Btn>}><div className="space-y-3 p-5">
   <p className="text-sm text-muted">原 New API 接口契约；仅当前已启用的兼容入口可调试。启用前先完成真实对账，不自动修改 Nginx。计数为本进程累计，重启清零，不保存调用者、参数、凭据或响应。</p>
   <div className="grid gap-3 sm:grid-cols-2">{entries.map(e=>{const v=status?.[e.key];return <button key={e.key} onClick={()=>change(e)} className={'rounded-lg border p-4 text-left '+(key===e.key?'border-teal-600 bg-teal-50':'border-line')}><div className="flex items-center justify-between gap-2"><b>{e.label}</b><Badge tone={v?.enabled?'good':'neutral'}>{v?v.enabled?'已启用':'未启用':'待读取'}</Badge></div><code className="mt-2 block text-xs">{e.path}</code><div className="mt-3 grid grid-cols-2 gap-2 text-xs text-muted"><span>调用 {fmt(v?.metrics?.calls)}</span><span>失败 {fmt(v?.metrics?.failures)}</span><span>忙拒绝 {fmt(v?.metrics?.busy)}</span><span>平均 {fmt(v?.metrics?.average_ms)} ms</span><span>进行中 {fmt(v?.metrics?.in_flight)}</span>{e.key==='ranking'&&<span>直接缓存命中 {fmt(v?.metrics?.direct_cache_hits)}</span>}</div></button>})}</div>
   <p className="text-xs text-muted">对客独立 DuckDB 通道：{status?.lane?.enabled?'已配置':'未启用'}；{status?.lane?.enabled?'内存 '+status.lane.budget?.memory_mb+' MB · CPU / 物理 I/O 与管理端共享':''}。直接命中不包含后台共享计算内部的缓存命中，不能作为完整命中率。</p>
  </div></Panel>
  <Panel title="接口文档"><div className="space-y-3 p-5 text-sm"><code className="font-semibold">GET {entry.path}</code><p>{entry.auth}</p><p>{entry.contract}</p><p className="text-xs text-muted">{entry.config}</p><div className="overflow-auto"><table><thead><tr><th>参数</th><th>含义</th><th>约束</th></tr></thead><tbody>{entry.fields.map(f=><tr key={f.key}><td><code>{f.key}</code></td><td>{f.label}</td><td>{f.hint}</td></tr>)}</tbody></table></div><pre className="whitespace-pre-wrap rounded bg-slate-50 p-3 text-xs">{entry.example}</pre></div></Panel>
  <Panel title="在线调试" extra={<Badge tone={enabled?'good':'neutral'}>{enabled?'实际接口':'仅文档'}</Badge>}><div className="space-y-4 p-5">
   {!enabled&&<p className="text-sm text-muted">入口尚未启用。{entry.config}</p>}
   {(window.location.protocol!=='https:'||!window.isSecureContext)&&<p className="text-sm text-amber-800">当前不是 HTTPS 安全入口，不能提交 New API 凭据；仍可查看文档与请求参数。</p>}
   <div className="grid gap-3 md:grid-cols-2">{entry.fields.map(f=><label key={f.key} className="flex flex-col gap-1 text-sm"><span>{f.label}</span>{f.options?<select value={values[f.key]} onChange={e=>setValues(old=>({...old,[f.key]:e.target.value}))} className="rounded border border-line p-2">{f.options.map(v=><option key={v}>{v}</option>)}</select>:<input value={values[f.key]} onChange={e=>setValues(old=>({...old,[f.key]:e.target.value}))} className="rounded border border-line p-2" placeholder={f.hint}/>}</label>)}
    <label className="flex flex-col gap-1 text-sm">New-Api-User<input value={uid} inputMode="numeric" onChange={e=>setUID(e.target.value)} className="rounded border border-line p-2"/></label>
    <label className="flex flex-col gap-1 text-sm">Authorization（本次使用）<input type="password" autoComplete="new-password" disabled={!enabled||window.location.protocol!=='https:'||!window.isSecureContext} value={token} onChange={e=>setToken(e.target.value)} placeholder="按 New API 原鉴权格式填写" className="rounded border border-line p-2"/></label>
   </div>
   <pre className="break-all whitespace-pre-wrap rounded bg-slate-50 p-3 text-xs">GET {url}</pre>
   <div className="flex flex-wrap gap-2"><Btn primary disabled={busy||!enabled||window.location.protocol!=='https:'||!window.isSecureContext||!/^[1-9][0-9]*$/.test(uid)||!token.trim()} onClick={run}>{busy?'请求中…':'发送请求'}</Btn>{busy&&<Btn onClick={()=>request.current?.abort()}>取消</Btn>}<Btn onClick={async()=>{try{await navigator.clipboard.writeText('GET '+url+'\nAuthorization: <New API 访问令牌>\nNew-Api-User: <用户 ID>');toast('已复制脱敏请求示例')}catch{toast('复制失败，请手工选择文本')}}}>复制请求示例</Btn></div>
   {error&&<p role="alert" className="text-sm text-red-700">{error}</p>}
   {result&&<div className="space-y-2"><div className="flex flex-wrap gap-3 text-sm"><b>HTTP {result.http}</b><span>{result.ms} ms</span>{result.redacted&&<span>脱敏响应</span>}<span className="text-muted">{result.snapshot||''}</span></div><pre className="max-h-[520px] overflow-auto whitespace-pre-wrap break-all rounded bg-slate-50 p-3 text-xs">{JSON.stringify(result.body,null,2)}</pre></div>}
  </div></Panel>
 </div>
}
