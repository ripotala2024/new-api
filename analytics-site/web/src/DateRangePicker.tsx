import React,{useEffect,useId,useLayoutEffect,useRef,useState} from 'react'
import {createPortal} from 'react-dom'
import './date-range.css'

export type DateRange={start:string;end:string}
type Boundary='start'|'end'
type Draft={startDate:string;startTime:string;endDate:string;endTime:string}
type Props={value:DateRange;onChange:(value:DateRange)=>void;dateOnly?:boolean;disabled?:boolean;anchor?:number;custom?:boolean}
const DAY=86400, SHANGHAI=8*3600, ROW=32
const pad=(v:number)=>String(v).padStart(2,'0')
const shanghaiValue=(epoch:number)=>new Date((Math.floor(epoch)+SHANGHAI)*1000).toISOString().slice(0,19)
const validDay=(s:string)=>/^\d{4}-\d{2}-\d{2}$/.test(s)&&Number.isFinite(Date.parse(s+'T00:00:00Z'))&&new Date(Date.parse(s+'T00:00:00Z')).toISOString().slice(0,10)===s
const validTime=(s:string)=>/^([01]\d|2[0-3]):[0-5]\d:[0-5]\d$/.test(s)
function parseShanghai(value:string,dateOnly=false){
 const normalized=dateOnly?value+'T00:00:00':value.length===16?value+':00':value
 const [d,t]=normalized.split('T')
 if(!validDay(d)||!validTime(t)||normalized!==d+'T'+t)return NaN
 return Date.parse(normalized+'+08:00')/1000
}
export function parseShanghaiRange(range:DateRange,dateOnly=false){
 const start=parseShanghai(range.start,dateOnly),end=parseShanghai(range.end,dateOnly)
 if(!Number.isFinite(start)||!Number.isFinite(end)||start<946684800||end>4102444800||end<=start||end-start>(dateOnly?365:366)*DAY)return null
 return {start,end}
}
function dayShift(date:string,days:number){return new Date(Date.parse(date+'T00:00:00Z')+days*DAY*1000).toISOString().slice(0,10)}
function monthShift(month:string,amount:number){
 const [y,m]=month.split('-').map(Number)
 const d=new Date(Date.UTC(y,m-1+amount,1))
 return d.toISOString().slice(0,7)
}
export function presetRange(preset:string,anchor?:number,dateOnly=false):DateRange{
 const epoch=Number.isFinite(anchor)&&Number(anchor)>0?Math.floor(Number(anchor)):Math.floor(Date.now()/1000)
 const now=shanghaiValue(epoch),today=now.slice(0,10)
 const weekday=new Date(today+'T00:00:00Z').getUTCDay()
 const start=preset==='yesterday'?dayShift(today,-1):preset==='7d'?dayShift(today,-6):preset==='30d'?dayShift(today,-29):preset==='60d'?dayShift(today,-59):preset==='week'?dayShift(today,-((weekday+6)%7)):preset==='month'?today.slice(0,7)+'-01':today
 if(dateOnly)return {start,end:preset==='yesterday'?today:dayShift(today,1)}
 return {start:start+'T00:00:00',end:preset==='yesterday'?today+'T00:00:00':now}
}
function toDraft(value:DateRange,dateOnly:boolean):Draft{
 function split(v:string){
  if(dateOnly)return [v,'00:00:00']
  const [d,t='00:00:00']=v.split('T')
  return [d,t.length===5?t+':00':t]
 }
 const [startDate,startTime]=split(value.start),[endDate,endTime]=split(value.end)
 return {startDate,startTime,endDate,endTime}
}
function fromDraft(d:Draft,dateOnly:boolean):DateRange{
 return {start:dateOnly?d.startDate:d.startDate+'T'+d.startTime,end:dateOnly?d.endDate:d.endDate+'T'+d.endTime}
}
function Glyph({name,size=16}:{name:'calendar'|'clock'|'left'|'right'|'double-left'|'double-right'|'close';size?:number}){
 const shapes={calendar:<><rect x="3" y="5" width="18" height="16" rx="2"/><path d="M7 3v4m10-4v4M3 10h18m-13 4h2m4 0h2m-8 3h2"/></>,clock:<><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></>,left:<path d="m15 5-7 7 7 7"/>,right:<path d="m9 5 7 7-7 7"/>, 'double-left':<path d="m11 5-7 7 7 7m8-14-7 7 7 7"/>, 'double-right':<path d="m5 5 7 7-7 7m8-14 7 7-7 7"/>,close:<path d="m6 6 12 12M18 6 6 18"/>}
 return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">{shapes[name]}</svg>
}
function Calendar({month,today,draft,onPick,onMove,index}:{month:string;today:string;draft:Draft;onPick:(date:string)=>void;onMove:(amount:number)=>void;index:number}){
 const [y,m]=month.split('-').map(Number)
 const first=new Date(Date.UTC(y,m-1,1)).getUTCDay(),days=new Date(Date.UTC(y,m,0)).getUTCDate()
 return <section className={'dr-calendar dr-calendar-'+index} aria-label={y+'年'+m+'月'}>
  <div className="dr-month-nav">
   <button type="button" className="dr-icon" aria-label={index===0?'上一年':'右侧上一年'} onClick={()=>onMove(-12)}><Glyph name="double-left"/></button>
   <button type="button" className="dr-icon" aria-label={index===0?'上个月':'右侧上个月'} onClick={()=>onMove(-1)}><Glyph name="left"/></button>
   <strong>{y}年 {m}月</strong>
   <button type="button" className="dr-icon" aria-label={index===0?'下个月':'右侧下个月'} onClick={()=>onMove(1)}><Glyph name="right"/></button>
   <button type="button" className="dr-icon" aria-label={index===0?'下一年':'右侧下一年'} onClick={()=>onMove(12)}><Glyph name="double-right"/></button>
  </div>
  <div className="dr-weekdays">{['日','一','二','三','四','五','六'].map(v=><span key={v}>{v}</span>)}</div>
  <div className="dr-days">{Array.from({length:42},(_,i)=>{
   const n=i-first+1
   if(n<1||n>days)return <span key={i} aria-hidden="true" className="dr-blank"/>
   const d=month+'-'+pad(n),endpoint=d===draft.startDate||d===draft.endDate,inside=validDay(draft.startDate)&&validDay(draft.endDate)&&d>draft.startDate&&d<draft.endDate
   return <button type="button" key={i} data-date={d} aria-label={d} aria-pressed={endpoint} className={'dr-day'+(endpoint?' dr-endpoint':inside?' dr-in-range':'')+(d===today?' dr-today':'')} onClick={()=>onPick(d)}>{n}</button>
  })}</div>
 </section>
}
// A real bounded, scroll-snapping column: 2 blank rows above and below the
// options center 00 at scrollTop=0 and the last value at the maximum offset.
function TimeWheel({name,max,value,onChange}:{name:string;max:number;value:number;onChange:(value:number)=>void}){
 const scroll=useRef<HTMLDivElement>(null),last=useRef<number|null>(null),id=useId()
 useLayoutEffect(()=>{
  const el=scroll.current
  if(el&&last.current!==value){last.current=value;el.scrollTop=value*ROW}
 },[value])
 function select(next:number){
  next=Math.min(max,Math.max(0,next))
  last.current=next
  if(scroll.current)scroll.current.scrollTop=next*ROW
  onChange(next)
 }
 return <div className="dr-wheel-wrap"><div className="dr-wheel-title">{name}</div>
  <div className="dr-wheel" role="listbox" aria-label={name} aria-activedescendant={id+'-'+value} data-testid={'time-wheel-'+name} data-value={value} tabIndex={0} ref={scroll}
   onScroll={e=>{const next=Math.max(0,Math.min(max,Math.round(e.currentTarget.scrollTop/ROW)));if(next!==last.current){last.current=next;onChange(next)}}}
   onKeyDown={e=>{const next=e.key==='Home'?0:e.key==='End'?max:e.key==='ArrowUp'?value-1:e.key==='ArrowDown'?value+1:e.key==='PageUp'?value-5:e.key==='PageDown'?value+5:null;if(next!==null){e.preventDefault();select(next)}}}>
   {Array.from({length:max+1},(_,n)=><button key={n} id={id+'-'+n} type="button" tabIndex={-1} role="option" aria-selected={n===value} className={'dr-wheel-option'+(n===value?' dr-wheel-selected':'')} onClick={()=>select(n)}>{pad(n)}</button>)}
  </div><div className="dr-wheel-mark" aria-hidden="true"/>
 </div>
}
export default function DateRangePicker({value,onChange,dateOnly=false,disabled=false,anchor,custom=false}:Props){
 const trigger=useRef<HTMLButtonElement>(null),panel=useRef<HTMLElement>(null),heading=useRef<HTMLHeadingElement>(null)
 const [open,setOpen]=useState(false),[draft,setDraft]=useState(()=>toDraft(value,dateOnly)),[active,setActive]=useState<Boundary>('start'),[showTime,setShowTime]=useState(false),[month,setMonth]=useState(()=>shanghaiValue(Date.now()/1000).slice(0,7))
 const [position,setPosition]=useState({left:12,top:12})
 const id=useId()
 const today=shanghaiValue(Number(anchor)>0?Number(anchor):Date.now()/1000).slice(0,10)
 const current=fromDraft(draft,dateOnly),valid=parseShanghaiRange(current,dateOnly)
 const activeTime=draft[active==='start'?'startTime':'endTime']
 const parts=validTime(activeTime)?activeTime.split(':').map(Number):[0,0,0]
 function startOpen(){
  if(disabled)return
  const d=toDraft(value,dateOnly)
  setDraft(d);setActive('start');setShowTime(false)
  setMonth(validDay(d.startDate)?d.startDate.slice(0,7):today.slice(0,7));setOpen(true)
 }
 function close(){setOpen(false)}
 function move(amount:number){setMonth(v=>{const next=monthShift(v,amount);return next>='2000-01'&&next<='2099-12'?next:v})}
 function activate(boundary:Boundary,withTime=false){
  setActive(boundary);setShowTime(withTime)
  const date=draft[boundary==='start'?'startDate':'endDate']
  if(validDay(date)&&date.slice(0,7)!==month&&(window.innerWidth<=640||date.slice(0,7)!==monthShift(month,1)))setMonth(date.slice(0,7))
 }
 function pick(d:string){
  const key=active==='start'?'startDate':'endDate'
  setDraft(old=>({...old,[key]:d}))
  if(active==='start')setActive('end')
  setShowTime(false)
 }
 function updateTime(index:number,next:number){
  const key=active==='start'?'startTime':'endTime'
  setDraft(old=>{const t=validTime(old[key])?old[key].split(':').map(Number):[0,0,0];t[index]=next;return {...old,[key]:t.map(pad).join(':')}})
 }
 function choosePreset(preset:string){
  const d=toDraft(presetRange(preset,dateOnly?undefined:anchor,dateOnly),dateOnly)
  setDraft(d);setMonth(d.startDate.slice(0,7));setActive('end');setShowTime(false)
 }
 useLayoutEffect(()=>{
  if(!open||!panel.current||!trigger.current)return
  function place(){
   const p=panel.current,t=trigger.current;if(!p||!t)return
   const r=t.getBoundingClientRect(),w=p.offsetWidth,h=p.offsetHeight
   const left=Math.max(12,Math.min(r.left,window.innerWidth-w-12))
   const below=r.bottom+8,above=r.top-h-8
   const top=window.innerWidth<=640?Math.max(12,(window.innerHeight-h)/2):below+h<=window.innerHeight-12?below:above>=12?above:Math.max(12,window.innerHeight-h-12)
   setPosition(old=>old.left===left&&old.top===top?old:{left,top})
  }
  place()
  const resize=new ResizeObserver(place)
  resize.observe(panel.current)
  window.addEventListener('resize',place)
  window.addEventListener('scroll',place,true)
  return()=>{resize.disconnect();window.removeEventListener('resize',place);window.removeEventListener('scroll',place,true)}
 },[open])
 useEffect(()=>{
  if(!open)return
  const previous=document.activeElement as HTMLElement|null,overflow=document.body.style.overflow
  document.body.style.overflow='hidden';heading.current?.focus({preventScroll:true})
  const keydown=(e:KeyboardEvent)=>{
   if(e.key==='Escape'){e.preventDefault();e.stopPropagation();close();return}
   if(e.key!=='Tab'||!panel.current)return
   const controls=Array.from(panel.current.querySelectorAll<HTMLElement>('button:not([disabled]):not([tabindex="-1"]),input:not([disabled]),[tabindex="0"]')).filter(el=>el.getClientRects().length>0)
   if(!controls.length)return
   const first=controls[0],last=controls[controls.length-1]
   if(e.shiftKey&&(document.activeElement===first||!panel.current.contains(document.activeElement)||document.activeElement===heading.current)){e.preventDefault();last.focus()}
   else if(!e.shiftKey&&(document.activeElement===last||!panel.current.contains(document.activeElement))){e.preventDefault();first.focus()}
  }
  document.addEventListener('keydown',keydown)
  return()=>{document.removeEventListener('keydown',keydown);document.body.style.overflow=overflow;previous?.focus({preventScroll:true})}
 },[open])
 // Keep the active wheel reachable on short/mobile viewports without
 // scrolling the underlying page or moving the confirmation footer.
 useLayoutEffect(()=>{
  if(!open||!showTime)return
  const body=panel.current?.querySelector<HTMLElement>('.dr-body')
  if(body)body.scrollTop=body.scrollHeight
 },[open,showTime,active])
 useEffect(()=>{if(disabled&&open)setOpen(false)},[disabled,open])
 const quick=[['today','今天'],['yesterday','昨天'],['7d','近7天'],['week','本周'],['30d','近30天'],['month','本月']]
 const endLabel=dateOnly?'结束日期':'结束时间'
 function field(boundary:Boundary){
  const isStart=boundary==='start',dateKey=isStart?'startDate':'endDate',timeKey=isStart?'startTime':'endTime'
  const label=isStart?'开始日期':'结束日期',timeLabel=isStart?'开始时间':endLabel
  return <div className={'dr-boundary'+(active===boundary?' dr-boundary-active':'')}>
   <div className="dr-boundary-label">{isStart?'开始（含）':'结束（不含）'}{active===boundary&&<span>正在选择</span>}</div>
   <div className="dr-edit-row">
    <div className="dr-edit-date"><button type="button" className="dr-icon" aria-label={'选择'+label} onClick={()=>activate(boundary)}><Glyph name="calendar"/></button><input aria-label={label} inputMode="text" spellCheck={false} value={draft[dateKey]} placeholder="YYYY-MM-DD" maxLength={10} onFocus={()=>activate(boundary)} onChange={e=>setDraft(v=>({...v,[dateKey]:e.target.value}))} onBlur={e=>{if(validDay(e.target.value)){const target=e.target.value.slice(0,7);if(target!==month&&(window.innerWidth<=640||target!==monthShift(month,1)))setMonth(target)}}}/></div>
    {!dateOnly&&<div className="dr-edit-time"><button type="button" className="dr-icon" aria-label={'调整'+timeLabel} onClick={()=>{if(active===boundary&&showTime)setShowTime(false);else activate(boundary,true)}}><Glyph name="clock"/></button><input aria-label={timeLabel} inputMode="text" spellCheck={false} value={draft[timeKey]} placeholder="HH:mm:ss" maxLength={8} onFocus={()=>activate(boundary,true)} onChange={e=>setDraft(v=>({...v,[timeKey]:e.target.value}))}/></div>}
   </div>
  </div>
 }
 const text=(s:string)=>s?s.replace('T',' '):'请选择'
 return <div className="dr-control">
  <button type="button" className={'dr-trigger'+(custom?' dr-trigger-custom':'')} data-testid="date-range-trigger" ref={trigger} disabled={disabled} aria-haspopup="dialog" aria-expanded={open} aria-controls={open?id:undefined} onClick={startOpen}>
   <Glyph name="calendar" size={17}/><span className="dr-trigger-value"><span>{text(value.start)}</span><span className="dr-trigger-separator">至</span><span>{text(value.end)}</span></span>{!dateOnly&&<span className="dr-custom-label">自定义</span>}
  </button>
  {open&&createPortal(<div className="dr-overlay" onMouseDown={e=>{if(e.target===e.currentTarget)close()}}>
   <section ref={panel} id={id} role="dialog" aria-modal="true" aria-labelledby={id+'-title'} className="dr-popover" style={position} data-testid="date-range-popover" onClick={e=>e.stopPropagation()} onKeyDown={e=>{if(e.key==='Enter'&&(e.target instanceof HTMLInputElement)){e.preventDefault()}}}>
    <header className="dr-header"><div><h2 ref={heading} tabIndex={-1} id={id+'-title'}>{dateOnly?'选择日期范围':'选择日期时间范围'}</h2><p>北京时间 · 开始含、结束不含</p></div><button className="dr-icon" type="button" aria-label="关闭日期选择器" onClick={close}><Glyph name="close" size={20}/></button></header>
    <div className="dr-body">
     <div className="dr-calendars"><Calendar month={month} today={today} draft={draft} index={0} onMove={move} onPick={pick}/><Calendar month={monthShift(month,1)} today={today} draft={draft} index={1} onMove={move} onPick={pick}/></div>
     <div className="dr-boundaries">{field('start')}{field('end')}</div>
     {!dateOnly&&showTime&&<div className="dr-time-panel" data-testid="time-picker-panel"><div className="dr-time-info"><strong>{active==='start'?'开始时间':'结束时间'}</strong><span>滚动或点击设置时、分、秒</span><div className="dr-time-shortcuts"><button type="button" onClick={()=>setDraft(v=>({...v,[active==='start'?'startTime':'endTime']:'00:00:00'}))}>00:00:00</button><button type="button" onClick={()=>setDraft(v=>({...v,[active==='start'?'startTime':'endTime']:'23:59:59'}))}>23:59:59</button></div></div>
      <div className="dr-wheels" key={active}><TimeWheel name="时" max={23} value={parts[0]} onChange={v=>updateTime(0,v)}/><span className="dr-time-colon">:</span><TimeWheel name="分" max={59} value={parts[1]} onChange={v=>updateTime(1,v)}/><span className="dr-time-colon">:</span><TimeWheel name="秒" max={59} value={parts[2]} onChange={v=>updateTime(2,v)}/></div>
     </div>}
    </div>
    <footer className="dr-footer"><div className="dr-presets">{quick.map(([key,label])=><button type="button" key={key} onClick={()=>choosePreset(key)}>{label}</button>)}</div>
     <div className="dr-footer-actions"><span role="status" className={valid?'dr-valid':'dr-invalid'}>{valid?dateOnly?((valid.end-valid.start)/DAY)+' 天':'请选择精确的结束边界；整天查询可选次日 00:00:00':'日期时间无效，结束需晚于开始（最多 '+(dateOnly?365:366)+' 天）'}</span><div className="dr-actions"><button type="button" onClick={close} className="dr-cancel">取消</button><button type="button" disabled={!valid} className="dr-confirm" onClick={()=>{if(valid){onChange(current);close()}}}>确定</button></div></div>
    </footer>
   </section></div>,document.body)}
 </div>
}
