import {createContext,useCallback,useContext,useEffect,useId,useLayoutEffect,useRef,useState,type ReactNode} from 'react'
import {createPortal} from 'react-dom'

export type ConfirmOptions={
 title:string
 message:string
 confirmLabel?:string
 cancelLabel?:string
 danger?:boolean
 details?:readonly {label:string;value:string}[]
}
type Request={id:number;owner:symbol;options:ConfirmOptions;resolve:(accepted:boolean)=>void;trigger:HTMLElement|null}
type Service={request:(owner:symbol,options:ConfirmOptions)=>Promise<boolean>;cancel:(owner:symbol)=>void}
const ConfirmContext=createContext<Service|null>(null)

// Shared with existing detail/maintenance modals. Closing a nested
// confirmation or unmounting its parent cannot leave the page scroll locked.
let scrollLocks=0,previousOverflow=''
export function lockDialogScroll(){
 if(scrollLocks++===0){previousOverflow=document.body.style.overflow;document.body.style.overflow='hidden'}
 let released=false
 return()=>{if(released)return;released=true;if(--scrollLocks===0)document.body.style.overflow=previousOverflow}
}

// One confirmation at a time. If a page disappears (logout, navigation,
// auth expiration), its pending action must resolve false, never proceed.
export function useConfirm(){
 const service=useContext(ConfirmContext)
 const owner=useRef(Symbol('confirm-owner'))
 const mounted=useRef(false)
 useLayoutEffect(()=>{mounted.current=true;return()=>{mounted.current=false;service?.cancel(owner.current)}},[service])
 return useCallback((options:ConfirmOptions)=>service&&mounted.current?service.request(owner.current,options):Promise.resolve(false),[service])
}

function Confirmation({request,finish,Btn,Icon}:{request:Request;finish:(accepted:boolean)=>void;Btn:any;Icon:any}){
 const dialog=useRef<HTMLDialogElement>(null)
 const titleID=useId(),descriptionID=useId()
 useLayoutEffect(()=>{
  const node=dialog.current
  if(!node){finish(false);return}
  try{
   // A styled HTML dialog is rendered by the application, not a browser
   // confirm/alert. The top layer also makes any existing detail modal inert.
   node.showModal()
   node.querySelector<HTMLElement>('[data-confirm-cancel] button')?.focus({preventScroll:true})
  }catch{finish(false);return}
  const unlockScroll=lockDialogScroll()
  return()=>{
   if(node.open)node.close()
   unlockScroll()
   if(request.trigger?.isConnected&&!request.trigger.matches(':disabled'))request.trigger.focus({preventScroll:true})
  }
 },[request,finish])
 const options=request.options
 return createPortal(<dialog ref={dialog} data-analytics-confirm role="alertdialog" aria-modal="true" aria-labelledby={titleID} aria-describedby={descriptionID}
  className="analytics-confirm-dialog bg-white text-ink shadow-2xl"
  onCancel={e=>{e.preventDefault();finish(false)}}
  onClose={()=>finish(false)}
  onKeyDown={e=>{if(e.key==='Escape'){e.preventDefault();e.stopPropagation();finish(false)}}}>
  <div className="flex items-start gap-3 border-b border-line px-5 py-4 sm:px-6">
   <div className={'flex size-10 shrink-0 items-center justify-center rounded-xl '+(options.danger?'bg-rose-50 text-rose-700':'bg-teal-50 text-accent')}><Icon name={options.danger?'alert':'shield'} size={21}/></div>
   <div className="min-w-0 flex-1 self-center"><h2 id={titleID} className="text-base font-semibold">{options.title}</h2></div>
   <button type="button" aria-label="关闭确认弹窗" className="rounded-lg p-1.5 text-muted hover:bg-slate-100" onClick={()=>finish(false)}><Icon name="close" size={18}/></button>
  </div>
  <div className="min-h-0 overflow-auto overscroll-contain px-5 py-5 sm:px-6">
   <p id={descriptionID} className="whitespace-pre-line break-words text-sm leading-6">{options.message}</p>
   {!!options.details?.length&&<dl className="mt-4 divide-y divide-line rounded-lg border border-line bg-slate-50 px-3">
    {options.details.map((item,i)=><div key={i} className="flex items-start justify-between gap-4 py-2.5 text-sm"><dt className="shrink-0 text-muted">{item.label}</dt><dd className="min-w-0 break-all text-right font-medium">{item.value}</dd></div>)}
   </dl>}
  </div>
  <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-line bg-slate-50/70 px-5 py-3.5 sm:px-6">
   <span data-confirm-cancel><Btn onClick={()=>finish(false)}>{options.cancelLabel||'取消'}</Btn></span>
   <span data-confirm-accept><Btn danger={!!options.danger} primary={!options.danger} onClick={()=>finish(true)}>{options.confirmLabel||'确认'}</Btn></span>
  </div>
 </dialog>,document.body)
}

export function ConfirmProvider({children,Btn,Icon}:{children:ReactNode;Btn:any;Icon:any}){
 const active=useRef<Request|null>(null)
 const serial=useRef(0)
 const [pending,setPending]=useState<Request|null>(null)
 const settle=useCallback((request:Request,accepted:boolean)=>{
  if(active.current!==request)return
  active.current=null
  setPending(null)
  request.resolve(accepted)
 },[])
 const service=useRef<Service>({
  request(owner,options){
   if(active.current)return Promise.resolve(false)
   return new Promise<boolean>(resolve=>{
    const request:Request={id:++serial.current,owner,options,resolve,trigger:document.activeElement instanceof HTMLElement?document.activeElement:null}
    active.current=request;setPending(request)
   })
  },
  cancel(owner){const request=active.current;if(request?.owner===owner)settle(request,false)}
 }).current
 useEffect(()=>()=>{const request=active.current;active.current=null;request?.resolve(false)},[])
 // The request-specific callback must remain stable while the same prompt is
 // open; otherwise status polling could close and re-open the dialog.
 const finish=useCallback((accepted:boolean)=>{if(pending)settle(pending,accepted)},[pending,settle])
 return <ConfirmContext.Provider value={service}>{children}{pending&&<Confirmation key={pending.id} request={pending} finish={finish} Btn={Btn} Icon={Icon}/>}</ConfirmContext.Provider>
}
