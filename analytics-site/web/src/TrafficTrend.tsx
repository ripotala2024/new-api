import {useEffect,useState} from 'react'
import {useEmbedLifecycle} from './embedLifecycle'

type Bucket={timestamp:number;total:number;reported:boolean;partial:boolean}
type Model={name:string;other?:boolean;counts:number[]}
type Snapshot={fetched_at:number;buckets:Bucket[];models:Model[]}
type Response={status:'disabled'|'ok'|'stale'|'unavailable'|'refreshing';error?:string;data?:Snapshot}
const colors=['#157f76','#5689d8','#a181cb','#d58ab0','#e0ac46','#49a7a5','#6486a3','#8aaf61','#bc7856','#8377bd','#388cc3','#cb6983','#a1aab5']
const number=(n:number)=>n.toLocaleString('zh-CN')
const fmt=(ts:number,opts:Intl.DateTimeFormatOptions)=>new Intl.DateTimeFormat('zh-CN',{timeZone:'Asia/Shanghai',hourCycle:'h23',...opts}).format(ts*1000)
const stamp=(ts:number)=>fmt(ts,{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'})
const modelKey=(m:Model)=>m.other?'other':'model:'+m.name
const errorText:Record<string,string>={
 TRAFFIC_SOURCE_PERMISSION:'现有只读数据源没有 quota_data 三个统计字段的 SELECT 权限，请联系数据库管理员。',
 TRAFFIC_SOURCE_SCHEMA:'当前 NewAPI 数据库缺少 quota_data 表或必需统计字段。',
 TRAFFIC_SOURCE_DATA_INVALID:'NewAPI 聚合数据格式异常或超出安全大小限制。',
 TRAFFIC_SOURCE_UNAVAILABLE:'暂时无法读取 NewAPI 原生统计，请检查现有 PostgreSQL 数据源。',
 TRAFFIC_SOURCE_MAINTENANCE:'数据源正在维护，暂停流量统计读取。'
}
function axisTop(max:number){
 const target=Math.max(1,max/4),magnitude=10**Math.floor(Math.log10(target))
 const tick=([1,2,5,10].find(n=>n*magnitude>=target)??10)*magnitude
 return tick*4
}
const axisNumber=(n:number)=>n>=100000?new Intl.NumberFormat('en',{notation:'compact',maximumFractionDigits:1}).format(n):number(n)

export default function TrafficTrend({api,Panel,Btn,active=true,refreshToken=0}:{api:(path:string,opts?:RequestInit)=>Promise<Response>;Panel:any;Btn:any;active?:boolean;refreshToken?:number}){
 const [result,setResult]=useState<Response|null>(null)
 const [hours,setHours]=useState(24),[selected,setSelected]=useState(''),[hover,setHover]=useState<number|null>(null)
 const [error,setError]=useState(''),[busy,setBusy]=useState(false),[revision,setRevision]=useState(0)
 const lifecycle=useEmbedLifecycle()
 const [chartNode,setChartNode]=useState<HTMLDivElement|null>(null),[chartWidth,setChartWidth]=useState(0)
 useEffect(()=>{
  if(!active||!chartNode)return
  const measure=()=>{const width=Math.floor(chartNode.clientWidth);if(width>0)setChartWidth(width)}
  measure()
  const observer=new ResizeObserver(measure);observer.observe(chartNode)
  return()=>observer.disconnect()
 },[active,chartNode])
 useEffect(()=>{
  if(!active||!lifecycle.active)return
  let alive=true,controller:AbortController|null=null
  async function load(){
   if(document.hidden||controller)return
   controller=new AbortController()
   setBusy(true)
   try{
    const value=await api('/traffic/trend',{signal:controller.signal})
    if(!alive)return
    setError('')
    setResult(old=>value.status==='refreshing'&&!value.data&&old?.data?{...value,data:old.data}:value)
   }catch(e:any){
    if(alive&&e?.name!=='AbortError')setError('分析站流量接口暂不可用，旧数据仅供参考。')
   }finally{
    controller=null
    if(alive)setBusy(false)
   }
  }
  void load()
  const timer=window.setInterval(load,60_000)
  document.addEventListener('visibilitychange',load)
  return()=>{alive=false;controller?.abort();window.clearInterval(timer);document.removeEventListener('visibilitychange',load)}
 },[api,active,lifecycle.active,lifecycle.refresh,revision,refreshToken])
 const data=result?.data
 const badge=error||result?.status==='stale'?'数据过期':result?.status==='unavailable'?'数据不可用':result?.status==='disabled'?'未启用':result?.status==='refreshing'||!result?'读取中':'已采集'
 const badgeClass=error||result?.status==='stale'||result?.status==='unavailable'?'bg-amber-50 text-amber-800':'bg-slate-100 text-slate-600'
 const extra=<div className="flex flex-wrap items-center gap-2"><span role="status" className={'rounded-md px-2 py-1 text-xs '+badgeClass}>{badge}</span><Btn icon="refresh" disabled={busy||!active||!lifecycle.active} onClick={()=>setRevision(n=>n+1)}>刷新</Btn></div>
 if(!data)return <Panel title="模型调用趋势" extra={extra}><div className="px-5 py-8 text-center text-sm text-muted">{error||(result?.status==='disabled'?'当前模式不提供真实 NewAPI 流量统计。':result?.status==='unavailable'?errorText[result.error||'']||'主站统计暂不可用。':'正在读取 NewAPI 的小时级模型调用统计…')}<p className="mt-2 text-xs">独立于镜像同步与历史查询，不占用 DuckDB 计算槽。</p></div></Panel>
 const offset=Math.max(0,data.buckets.length-hours),buckets=data.buckets.slice(offset)
 const models=data.models.filter(m=>m.counts.slice(offset).some(n=>n>0))
 const activeSelected=models.some(m=>modelKey(m)===selected)?selected:''
 const series=activeSelected?models.filter(m=>modelKey(m)===activeSelected):models
 const values=buckets.map((_,i)=>series.reduce((sum,m)=>sum+(m.counts[offset+i]||0),0))
 const total=buckets.reduce((sum,b)=>sum+b.total,0)
 const lastComplete=[...buckets].reverse().find(b=>!b.partial)
 const peak=Math.max(0,...values),max=axisTop(peak)
 // Draw in CSS pixels: width follows the container, height and font size do not scale with width.
 const W=Math.max(chartWidth,hours===48?1120:hours===24?680:480),H=264,L=62,R=16,T=14,B=42,plotH=H-T-B,step=(W-L-R)/Math.max(1,buckets.length)
 const selectedIndex=buckets.findIndex(b=>b.timestamp===hover)
 const focusIndex=selectedIndex>=0?selectedIndex:Math.max(0,buckets.length-1)
 const focus=buckets[focusIndex]
 const color=(m:Model)=>m.other?colors[12]:colors[data.models.indexOf(m)%12]
 const labelStep=Math.max(1,Math.ceil(54/step))
 const stale=!!error||result?.status==='stale'
 const warning=error||(result?.status==='stale'?errorText[result.error||'']||'主站统计刷新失败。':'')
 return <Panel title="模型调用趋势" extra={extra}>
  <div className="min-w-0 space-y-3 px-4 py-3 sm:px-5" data-testid="traffic-trend">
   <div className="flex flex-wrap items-start justify-between gap-3">
    <div className="text-xs leading-5 text-muted">同源 NewAPI · 小时粒度 · 北京时间<br/>采集时间：<span className="num font-medium text-ink">{stamp(data.fetched_at)}</span>（非落库水位）</div>
    <div role="group" aria-label="流量图时间范围" className="flex rounded-lg border border-line bg-slate-50 p-1">
     {[12,24,48].map(n=><button key={n} type="button" aria-pressed={hours===n} onClick={()=>{setHours(n);setHover(null)}} className={'rounded-md px-3 py-1.5 text-xs font-medium '+(hours===n?'bg-white text-accent shadow-sm':'text-muted hover:text-ink')}>{n}小时</button>)}
    </div>
   </div>
   {stale&&<div role="alert" className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900">{warning} 当前显示最近一次成功采集的旧数据，不能据此判断断流。</div>}
   <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
    <div className="rounded-lg bg-slate-50 px-3 py-2"><div className="text-xs text-muted">近 {hours} 小时已记录调用</div><div className="num mt-0.5 text-lg font-semibold">{number(total)}</div></div>
    <div className="rounded-lg bg-slate-50 px-3 py-2"><div className="text-xs text-muted">上一完整小时已记录调用</div><div className="num mt-0.5 text-lg font-semibold">{lastComplete?.reported?number(lastComplete.total):'无记录'}</div></div>
    <div className="col-span-2 rounded-lg bg-slate-50 px-3 py-2 sm:col-span-1"><div className="text-xs text-muted">显示模型</div><div className="mt-1 text-sm font-semibold">{activeSelected?(series[0]?.name||'未命名模型'):'主要模型 + 其他'}<span className="ml-2 text-xs font-normal text-muted">最多12个主要模型</span></div></div>
   </div>
   <div ref={setChartNode} className="min-w-0 max-w-full overflow-x-auto scrollbar" data-testid="traffic-chart-scroll" aria-label="按小时堆叠的模型调用量图">
    <svg data-testid="traffic-chart" viewBox={'0 0 '+W+' '+H} width={W} height={H} className="block shrink-0 max-w-none" style={{width:W,height:H,maxWidth:'none'}} role="group" aria-label="每小时模型调用次数">
     {[0,1,2,3,4].map(i=>{
      const y=T+plotH*(1-i/4)
      return <g key={i}><line x1={L} y1={y} x2={W-R} y2={y} stroke="#e5eaf0"/><text x={L-8} y={y+4} textAnchor="end" fill="#64748b" fontSize="11">{axisNumber(max*i/4)}</text></g>
     })}
     {buckets.map((b,i)=>{
      const x=L+i*step,barWidth=Math.max(2,Math.min(44,step*.72)),barX=x+(step-barWidth)/2
      let acc=0
      return <g key={b.timestamp} tabIndex={0} role="button" aria-label={stamp(b.timestamp)+' '+(b.reported?number(b.total)+'次':'无消费记录')+(b.partial?'，当前小时未结束':'')} onMouseEnter={()=>setHover(b.timestamp)} onFocus={()=>setHover(b.timestamp)} onClick={()=>setHover(b.timestamp)} onKeyDown={e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();setHover(b.timestamp)}}}>
       {b.partial&&<rect x={x+1} y={T} width={step-2} height={plotH} rx={2} fill="#fef3c7" opacity=".65"/>}
       {hover===b.timestamp&&<rect x={x} y={T} width={step} height={plotH} fill="#94a3b8" opacity=".12"/>}
       {series.map(m=>{
        const v=m.counts[offset+i]||0,base=acc;acc+=v
        return v>0?<rect key={modelKey(m)} x={barX} y={T+plotH-(base+v)/max*plotH} width={barWidth} height={v/max*plotH} fill={color(m)}/>:null
       })}
       {!b.reported&&<line x1={barX} x2={barX+barWidth} y1={T+plotH-2} y2={T+plotH-2} stroke="#94a3b8" strokeWidth="2" strokeDasharray="3 2"/>}
       {i%labelStep===0&&<text x={x+step/2} y={H-B+16} textAnchor="middle" fill="#64748b" fontSize="11">{fmt(b.timestamp,{hour:'2-digit',minute:'2-digit'})}</text>}
       {(i===0||fmt(b.timestamp,{hour:'2-digit',minute:'2-digit'})==='00:00')&&<text x={x+step/2} y={H-B+30} textAnchor="middle" fill="#64748b" fontSize="10">{fmt(b.timestamp,{month:'2-digit',day:'2-digit'})}</text>}
       <rect x={x} y={T} width={step} height={plotH} fill="transparent"/>
      </g>
     })}
    </svg>
   </div>
   <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
    {models.map(m=><button key={modelKey(m)} type="button" aria-pressed={!activeSelected||activeSelected===modelKey(m)} onClick={()=>setSelected(activeSelected===modelKey(m)?'':modelKey(m))} className={'inline-flex max-w-full items-center gap-1.5 rounded px-1 py-0.5 hover:bg-slate-100 '+(activeSelected&&activeSelected!==modelKey(m)?'opacity-40':'')}><span className="size-2.5 shrink-0 rounded-sm" style={{background:color(m)}}/><span className="break-all text-left">{m.name||'未命名模型'}{m.other?'（汇总）':''}</span></button>)}
    {activeSelected&&<button type="button" className="text-accent underline" onClick={()=>setSelected('')}>显示全部</button>}
   </div>
   {focus&&<div className="rounded-lg border border-line px-3 py-2.5 text-xs" aria-live="polite">
    <div className="flex flex-wrap items-center gap-2 font-medium"><span>{stamp(focus.timestamp)}</span><span className="text-muted">·</span><span>{focus.reported?'总计 '+number(focus.total)+' 次':'无消费记录'}</span>{focus.partial&&<span className="rounded bg-amber-50 px-2 py-0.5 text-amber-800">当前小时 · 未完整</span>}</div>
    <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-muted">{models.filter(m=>m.counts[offset+focusIndex]>0).sort((a,b)=>b.counts[offset+focusIndex]-a.counts[offset+focusIndex]).map(m=><span key={modelKey(m)} className="break-all">{m.name||'未命名模型'} <b className="num text-ink">{number(m.counts[offset+focusIndex])}</b></span>)}</div>
   </div>}
   <p className="text-xs leading-5 text-muted">黄色背景：当前小时未完整；底部虚线：无消费记录，不等同于确认断流。约每5分钟读取一次聚合数据；模型筛选不改变全站合计。<span className="ml-1">当前仅展示趋势，不自动发送告警。</span></p>
  </div>
 </Panel>
}
