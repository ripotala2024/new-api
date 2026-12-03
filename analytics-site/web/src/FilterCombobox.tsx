import {useEmbedLifecycle} from './embedLifecycle'
import React,{useEffect,useId,useRef,useState} from 'react'
import {parseShanghaiRange,type DateRange} from './DateRangePicker'
type Props={field:string;category?:string;label:string;value:string;dateOnly?:boolean;idSuggestions?:boolean;onChange:(s:string)=>void;range:DateRange;api:(path:string,opts?:RequestInit)=>Promise<any>}
export default function FilterCombobox({field,category="common",label,value,onChange,range,api,dateOnly=false,idSuggestions=false}:Props){
 const {active:frameActive}=useEmbedLifecycle()
 const id=useId(),root=useRef<HTMLDivElement>(null)
 const [open,setOpen]=useState(false),[items,setItems]=useState<{value:string;label:string}[]>([]),[loading,setLoading]=useState(false),[complete,setComplete]=useState(true),[active,setActive]=useState(-1),[failed,setFailed]=useState(false)
 const w=parseShanghaiRange(range,dateOnly)
 useEffect(()=>{
  if(!frameActive||!open||!w)return
  const controller=new AbortController()
  setItems([]);setActive(-1);setLoading(true);setFailed(false)
  const timer=setTimeout(async()=>{
   try{
    const params=new URLSearchParams({field,category,keyword:value,start:String(w.start),end:String(w.end)})
    const r=await api('/filter-options?'+params,{signal:controller.signal})
    if(!controller.signal.aborted){setItems(idSuggestions?(Array.isArray(r.choices)?r.choices:[]):(Array.isArray(r.items)?r.items.map((v:string)=>({value:v,label:v})):[]));setComplete(r.complete===true)}
   }catch(e){if(!controller.signal.aborted)setFailed(true)}
   finally{if(!controller.signal.aborted)setLoading(false)}
  },250)
  return()=>{clearTimeout(timer);controller.abort()}
 },[frameActive,open,field,category,value,w?.start,w?.end,api,idSuggestions])
 useEffect(()=>{if(!frameActive)setOpen(false)},[frameActive])
 useEffect(()=>{
  if(!open)return
  const outside=(e:MouseEvent)=>{if(!root.current?.contains(e.target as Node))setOpen(false)}
  document.addEventListener('mousedown',outside);return()=>document.removeEventListener('mousedown',outside)
 },[open])
 const choose=(v:string)=>{onChange(v);setOpen(false);setActive(-1)}
 return <div ref={root} className="relative min-w-0">
  <label className="flex flex-col gap-1.5"><span className="text-xs font-medium text-muted">{label}</span><div className="flex rounded-lg border border-line bg-white focus-within:ring-1 focus-within:ring-teal-500">
   <input aria-label={label} role="combobox" aria-expanded={open} aria-controls={id} aria-autocomplete="list" aria-activedescendant={active>=0?id+'-'+active:undefined} autoComplete="off" className="min-w-0 flex-1 bg-transparent px-3 py-2.5 text-sm outline-none" value={value} placeholder={idSuggestions?"输入 ID 或搜索名称":"输入或下拉搜索"} onFocus={()=>setOpen(true)} onChange={e=>{onChange(e.target.value);setOpen(true)}} onKeyDown={e=>{
    if(e.key==='ArrowDown'){e.preventDefault();setOpen(true);setActive(i=>Math.min(i+1,items.length-1))}
    else if(e.key==='ArrowUp'){e.preventDefault();setActive(i=>Math.max(0,i-1))}
    else if(e.key==='Escape'){e.stopPropagation();setOpen(false)}
    else if(e.key==='Enter'&&open&&active>=0&&items[active]){e.preventDefault();choose(items[active].value)}
    else if(e.key==='Tab')setOpen(false)
   }}/>
   <button type="button" className="px-2 text-muted" aria-label={'展开'+label+'选项'} onClick={()=>setOpen(v=>!v)}>{open?'▴':'▾'}</button>
  </div></label>
  {open&&<div className="absolute left-0 right-0 top-full z-30 mt-1 rounded-lg border border-line bg-white p-1 shadow-lg">
   <div id={id} role="listbox" className="max-h-48 overflow-auto">{items.map((v,i)=><button key={v.value} id={id+'-'+i} role="option" aria-selected={i===active} type="button" onMouseDown={e=>e.preventDefault()} onClick={()=>choose(v.value)} className={'block w-full break-all rounded px-2 py-2 text-left text-xs '+(i===active?'bg-teal-50 text-accent':'hover:bg-slate-50')}>{v.label}</button>)}</div>
   <p className="px-2 py-1 text-[11px] text-muted">{loading?'正在匹配…':failed?'暂时无法加载选项，可手工输入精确值':items.length?complete?(idSuggestions?'选择名称，或直接输入 ID':'选择原始名称'):'最多显示30个近期匹配，可继续输入':'没有匹配，可直接输入精确值'}</p>
  </div>}
 </div>
}
