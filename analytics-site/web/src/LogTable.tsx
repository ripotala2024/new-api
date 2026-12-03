import React,{useContext,useEffect,useId,useRef,useState} from 'react'
import {createPortal} from 'react-dom'
import {CurrencyContext,quotaCny} from './currency'
import './log-table.css'
import {useNarrowLayout} from './useNarrowLayout'

type LogRow=Record<string,any>
type Props={rows:LogRow[];columns:string[];labels:Record<string,string>;onRow:(row:LogRow)=>void;onCopy:(value:string)=>Promise<boolean>;empty?:React.ReactNode}
type Tip={key:string;title:string;value:string;left:number;top:number;above:boolean}
type ValueProps={field:string;label:string;value:string;copy?:string;tone?:string;mono?:boolean;tooltip?:string;avatar?:string;children?:React.ReactNode}

const types:Record<string,[string,string]>={'1':['充值','credit'],'2':['消费','consume'],'3':['管理','admin'],'4':['系统','neutral'],'5':['错误','error'],'6':['退款','refund']}
const dateFormatter=new Intl.DateTimeFormat('sv-SE',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'})
const formatDate=(v:any)=>Number(v)>0?dateFormatter.format(new Date(Number(v)*1000)):''
const has=(v:any)=>v!==undefined&&v!==null&&v!==''
const numeric=(v:any)=>has(v)&&Number.isFinite(Number(v))?Number(v):undefined
const number=(v:any)=>numeric(v)===undefined?'':Number(v).toLocaleString('en-US',{maximumFractionDigits:3})
const seconds=(v:any)=>numeric(v)===undefined?'':Number(v).toLocaleString('en-US',{maximumFractionDigits:3,useGrouping:false})+' s'
const raw=(v:any)=>has(v)?String(v):''
const tones:Record<string,string>={group_name:'group',model_name:'model',token_name:'token',client_name:'client',login_method:'client',platform:'client',action:'neutral',error_type:'error',error_code:'error',usage_backfill_status:'admin'}
const monoFields=new Set(['request_id','upstream_request_id','ip','id','source_id','user_id','token_id','task_id','mj_id','user_agent','client_version','sdk_version'])
function statusTone(value:string){return /^(success|succeeded|done|completed|ok|not_needed)$/i.test(value)?'consume':/^(failed|failure|error|abnormal|cancelled|canceled)$/i.test(value)?'error':/^(warning|pending|running|submitted|in_progress|skipped)$/i.test(value)?'warn':'neutral'}
function Chevron(){return <svg aria-hidden="true" width="12" height="12" viewBox="0 0 16 16" fill="none"><path d="m6 3 5 5-5 5" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round"/></svg>}

// Direct user click only. Clipboard API may be absent at an HTTP mirror
// address; a scoped textarea/execCommand fallback supports those browsers.
export async function copyLogText(value:string):Promise<boolean>{
 if(!value)return false
 try{if(navigator.clipboard?.writeText){await navigator.clipboard.writeText(value);return true}}catch{}
 const previous=document.activeElement as HTMLElement|null
 const selection=window.getSelection()
 const ranges:Range[]=[]
 if(selection){for(let i=0;i<selection.rangeCount;i++)ranges.push(selection.getRangeAt(i).cloneRange())}
 const field=document.createElement('textarea')
 field.value=value
 field.readOnly=true
 field.setAttribute('aria-label','复制文本')
 field.style.position='fixed'
 field.style.left='-10000px'
 field.style.top='0'
 // Keep focus inside an open modal if copying from the log inspector.
 const host=previous?.closest('[role="dialog"]')||document.body
 host.appendChild(field)
 let ok=false
 try{field.focus({preventScroll:true});field.select();field.setSelectionRange(0,value.length);ok=document.execCommand('copy')}catch{}finally{
  field.remove()
  previous?.focus({preventScroll:true})
  if(selection){selection.removeAllRanges();ranges.forEach(range=>{try{selection.addRange(range)}catch{}})}
 }
 return ok
}

export default function LogTable({rows,columns,labels,onRow,onCopy,empty}:Props){
 const currency=useContext(CurrencyContext)
 const narrow=useNarrowLayout()
 const [tip,setTip]=useState<Tip|null>(null)
 const [copied,setCopied]=useState('')
 const tooltipID=useId()
 const tipOwner=useRef('')
 const timer=useRef<ReturnType<typeof setTimeout>|null>(null)
 function hideTip(key?:string){if(key&&tipOwner.current!==key)return;tipOwner.current='';setTip(null)}
 useEffect(()=>{
  const close=()=>hideTip()
  // Capture scroll from the table's horizontal scroll container as well.
  window.addEventListener('scroll',close,true)
  window.addEventListener('resize',close)
  return()=>{window.removeEventListener('scroll',close,true);window.removeEventListener('resize',close);if(timer.current)clearTimeout(timer.current)}
 },[])
 useEffect(()=>{hideTip()},[rows,columns,narrow])
 function showTip(el:HTMLElement,key:string,title:string,value:string){
  const bounds=el.getBoundingClientRect()
  const width=Math.min(340,window.innerWidth-24)
  const above=window.innerHeight-bounds.bottom<200&&bounds.top>window.innerHeight-bounds.bottom
  tipOwner.current=key
  setTip({key,title,value,left:Math.max(12,Math.min(bounds.left,window.innerWidth-width-12)),top:above?bounds.top-8:bounds.bottom+8,above})
 }
 function valueButton(rowKey:string,p:ValueProps){
  if(!p.value)return <span className="lt-empty">—</span>
  const copy=p.copy??p.value,key=rowKey+':'+p.field
  const tooltip=p.tooltip??p.value
  return <button type="button" data-testid={'log-copy-'+p.field} data-copy-field={p.field} aria-label={'复制'+p.label+'：'+copy} aria-describedby={tip?.key===key?tooltipID:undefined}
   className={'lt-value '+(p.tone?'lt-tag lt-'+p.tone:'lt-plain')+(p.mono?' lt-mono':'')+(p.avatar?' lt-user':'')+(copied===key?' lt-copied':'')}
   onMouseEnter={e=>showTip(e.currentTarget,key,p.label,tooltip)} onMouseLeave={()=>hideTip(key)}
   onFocus={e=>showTip(e.currentTarget,key,p.label,tooltip)} onBlur={()=>hideTip(key)}
   onClick={async e=>{e.stopPropagation();hideTip();if(await onCopy(copy)){setCopied(key);if(timer.current)clearTimeout(timer.current);timer.current=setTimeout(()=>setCopied(''),800)}}}>
   {p.avatar&&<span className="lt-avatar" aria-hidden="true">{p.avatar}</span>}<span className="lt-value-text">{p.children??p.value}</span>
  </button>
 }
 function cell(row:LogRow,key:string,col:string){
  const label=labels[col]||col,v=row[col]
  if(col==='channel_id'){
   const id=numeric(v)
   return id!==undefined&&id>0?valueButton(key,{field:col,label:'渠道 ID',value:String(id),copy:String(id),tone:'channel',tooltip:'渠道 #'+id+' · '+(raw(row.channel_name)||'名称未记录')}):<span className="lt-empty">—</span>
  }
  if(col==='channel_name')return valueButton(key,{field:col,label:'渠道名称',value:raw(v),tone:'channel',tooltip:(raw(row.channel_name)||'')+(numeric(row.channel_id)?' · ID '+row.channel_id:'')})
  if(col==='username'){
   const name=raw(v)
   return valueButton(key,{field:col,label:'用户名',value:name,avatar:name?Array.from(name)[0].toUpperCase():undefined})
  }
  if(col==='type'){
   const item=types[raw(v)]||[raw(v),'neutral']
   return valueButton(key,{field:col,label,value:item[0],tone:item[1]})
  }
  if(col==='performance'){
   const total=seconds(row.use_time),first=numeric(row.frt_ms),frt=first!==undefined&&first>0?seconds(first/1000):''
   return <div className="lt-performance" data-testid="log-performance">
    {valueButton(key,{field:'performance_use_time',label:'总用时',value:total,tone:'timing',tooltip:'总用时 '+(total||'未记录')})}
    {valueButton(key,{field:'performance_frt_ms',label:'首字延迟',value:frt,tone:'first',tooltip:'首字延迟 '+(frt||'未记录')})}
    {typeof row.is_stream==='boolean'&&valueButton(key,{field:'performance_is_stream',label:'请求模式',value:row.is_stream?'流':'非流',tone:row.is_stream?'stream':'neutral',tooltip:row.is_stream?'流式请求':'非流式请求'})}
    {row.stream_error===true&&valueButton(key,{field:'performance_stream_error',label:'流异常',value:'异常',tone:'error',tooltip:'已记录流式异常'})}
   </div>
  }
  if(col==='prompt_tokens'){
   const cache=numeric(row.cache_tokens),write=numeric(row.cache_creation_tokens)
   return <div className="lt-token-count">
    {valueButton(key,{field:col,label,value:number(v),copy:raw(v),mono:true})}
    {((cache??0)>0||(write??0)>0)&&<div className="lt-token-sub">
     {(cache??0)>0&&valueButton(key,{field:'input_cache_tokens',label:'缓存命中 Token',value:'命中 '+number(cache),copy:String(cache),tone:'cache',tooltip:'缓存命中 '+number(cache)+' Token'})}
     {(write??0)>0&&valueButton(key,{field:'input_cache_creation_tokens',label:'缓存创建 Token',value:'创建 '+number(write),copy:String(write),tone:'first',tooltip:'缓存创建 '+number(write)+' Token'})}
    </div>}
   </div>
  }
  if(col==='quota'||col==='original_quota'){
   const amount=quotaCny(v,currency)
   return valueButton(key,{field:col,label,value:has(v)&&amount!=='—'?amount:'',mono:true})
  }
  if(col==='use_time')return valueButton(key,{field:col,label,value:seconds(v),tone:'timing'})
  if(col==='frt_ms')return valueButton(key,{field:col,label,value:(numeric(v)??0)>0?number(v)+' ms':'',tone:'first'})
  if(col==='is_stream'||col==='stream_error')return valueButton(key,{field:col,label,value:typeof v==='boolean'?(col==='stream_error'?(v?'异常':'正常'):(v?'流式':'非流式')):'',tone:v?(col==='stream_error'?'error':'stream'):'neutral'})
  if(col==='status'||col==='usage_backfill_status')return valueButton(key,{field:col,label,value:raw(v),tone:statusTone(raw(v))})
  if(col==='status_code')return valueButton(key,{field:col,label,value:raw(v),tone:(numeric(v)??0)>=400?'error':'neutral'})
  if(['created_at','submit_time','updated_at'].includes(col))return valueButton(key,{field:col,label,value:formatDate(v),mono:true})
  if(['completion_tokens','cache_tokens','cache_creation_tokens'].includes(col))return valueButton(key,{field:col,label,value:number(v),copy:raw(v),mono:true,tone:col==='cache_tokens'?'cache':col==='cache_creation_tokens'?'first':undefined})
  return valueButton(key,{field:col,label,value:raw(v),tone:tones[col],mono:monoFields.has(col)})
 }
 if(!rows.length)return <>{empty??null}</>
 // Keep column selection authoritative. The compact list reorders selected
 // fields by operational importance; all remaining selected fields are
 // reachable in an inline disclosure, and the original detail is intact.
 if(narrow)return <div className="lt-mobile" data-testid="log-mobile-list">
  <p className="lt-mobile-hint">点击字段复制完整值 · 点击详情查看原始记录</p>
  {rows.map((row,index)=>{
   const key=String(row.site||'')+':'+String(row.source_id||row.id||index)+':'+index
   const open=()=>{hideTip();onRow(row)}
   const selected=(col:string)=>columns.includes(col)
   const head=['model_name','type','status','quota'].filter(selected)
   const times=['created_at','submit_time'].filter(selected)
   const primary=['username','user_id','channel_id','channel_name','token_name','group_name','task_id','mj_id','login_method','platform','action','ip','performance','prompt_tokens','completion_tokens'].filter(selected)
   // IP is an important login field but usually secondary for usage logs.
   if(selected('model_name')&&primary.includes('ip'))primary.splice(primary.indexOf('ip'),1)
   const shown=new Set([...head,...times,...primary])
   const extra=columns.filter(col=>!shown.has(col))
   const metric=(col:string)=><div key={col} className={'lt-mobile-field lt-mobile-'+col}><span className="lt-mobile-label">{col==='channel_id'?'渠道':labels[col]||col}</span><div>{cell(row,key,col)}</div></div>
   return <article key={key} className="lt-mobile-row" data-testid="log-mobile-row" data-log-id={row.id}>
    <div className="lt-mobile-head">
     <div className="lt-mobile-name">{head.filter(col=>col!=='quota').map(col=><div key={col}>{cell(row,key,col)}</div>)}{times.map(col=><div className="lt-mobile-time" key={col}>{cell(row,key,col)}</div>)}</div>
     <div className="lt-mobile-right">{selected('quota')&&<div className="lt-mobile-cost"><span className="lt-mobile-label">{labels.quota||'消费金额'}</span>{cell(row,key,'quota')}</div>}<button type="button" className="lt-detail lt-mobile-detail" onClick={open}>详情 <span aria-hidden="true">›</span></button></div>
    </div>
    {!!primary.length&&<div className="lt-mobile-grid">{primary.map(metric)}</div>}
    {!!extra.length&&<details className="lt-mobile-more"><summary>更多字段</summary><div className="lt-mobile-grid">{extra.map(metric)}</div></details>}
   </article>
  })}
  {tip&&createPortal(<div id={tooltipID} role="tooltip" className="lt-tooltip" style={{left:tip.left,top:tip.top,transform:tip.above?'translateY(-100%)':undefined}}><div className="lt-tooltip-label">{tip.title}</div><div className="lt-tooltip-value">{tip.value}</div><div className="lt-tooltip-note">点击复制</div></div>,document.body)}
 </div>
 return <>
  <div className="lt-hint"><span>点击字段复制完整值</span><span className="lt-hint-dot">·</span><span>悬停查看原文 / 渠道名称</span><span className="lt-hint-dot">·</span><span>点击行空白处查看详情</span></div>
  <div className="lt-scroll scrollbar" data-testid="log-table-scroll"><table className="lt-table" data-testid="log-table"><thead><tr>
   <th scope="col" className="lt-expand-head" aria-label="详情入口"/>
   {columns.map(col=><th scope="col" key={col} data-column={col}>{col==='channel_id'?'渠道':labels[col]||col}</th>)}
   <th scope="col" className="lt-action">操作</th>
  </tr></thead><tbody>{rows.map((row,index)=>{
   const key=String(row.site||'')+':'+String(row.source_id||row.id||index)+':'+index
   const open=()=>{hideTip();onRow(row)}
   return <tr key={key} data-testid="log-row" data-log-id={row.id} tabIndex={0} aria-label={'日志 '+row.id+'，按 Enter 查看详情'}
    onClick={e=>{const target=e.target as HTMLElement;if(target.closest('button,a,input,select,textarea,[data-no-row]'))return;if(window.getSelection()?.isCollapsed===false)return;open()}}
    onKeyDown={e=>{if(e.target===e.currentTarget&&(e.key==='Enter'||e.key===' ')){e.preventDefault();open()}}}>
    <td className="lt-expand-cell" data-testid="log-row-whitespace"><Chevron/></td>
    {columns.map(col=><td key={col} data-column={col} className={'lt-cell lt-col-'+col}>{cell(row,key,col)}</td>)}
    <td className="lt-action"><button type="button" className="lt-detail" onClick={e=>{e.stopPropagation();open()}}>详情</button></td>
   </tr>
  })}</tbody></table></div>
  {tip&&createPortal(<div id={tooltipID} role="tooltip" className="lt-tooltip" style={{left:tip.left,top:tip.top,transform:tip.above?'translateY(-100%)':undefined}}><div className="lt-tooltip-label">{tip.title}</div><div className="lt-tooltip-value">{tip.value}</div><div className="lt-tooltip-note">点击复制</div></div>,document.body)}
 </>
}
