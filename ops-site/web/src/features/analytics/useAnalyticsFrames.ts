import {useEffect,useLayoutEffect,useRef,useState} from 'react'
import {getJSON,describeError} from '../../lib/api'

export type FramePage='overview'|'rank'|'logs'|'bills'|'error-governance'|'error-overview'
export type FrameDescriptor={origin:string;revision:string;station_id:string}
export type CachedFrame={
 id:string;scope:string;page:FramePage;src:string;title:string
 descriptor:FrameDescriptor;state:'loading'|'ready'|'legacy'|'failed'|'expired'
 loadedAt:number;expiresAt:number;lastUsed:number;refresh:number
}
type Pool={entries:CachedFrame[];activeID:string|null}
const maxFrames=4
const legacyGrace=8000
const authRetryDelay=60000
const sessionLimit=1800000
const empty=():Pool=>({entries:[],activeID:null})
const randomID=()=>Array.from(crypto.getRandomValues(new Uint8Array(16)),n=>n.toString(16).padStart(2,'0')).join('')
function validDescriptor(d:FrameDescriptor){
 try{return new URL(d.origin).origin===d.origin&&d.origin.startsWith('https://')&&/^[a-f0-9]{64}$/.test(d.revision)&&typeof d.station_id==='string'}catch{return false}
}
function isReusable(f:CachedFrame,now:number){return f.state==='ready'&&f.expiresAt>now}

// The same DOM iframe survives navigation. Its grant stays in the original
// browsing context, never in this pool, localStorage or a reusable URL.
export function activateFrame(pool:Pool,scope:string,page:FramePage,title:string,d:FrameDescriptor,now:number,newID:string,force:boolean,refresh:boolean):Pool{
 let entries=pool.entries.filter(f=>
  (f.descriptor.station_id!==d.station_id||f.descriptor.revision===d.revision)&&
  (f.scope!==scope||f.descriptor.revision===d.revision&&f.descriptor.origin===d.origin)&&
  (isReusable(f,now)||f.id===pool.activeID&&f.scope===scope&&f.state==='loading'))
 let current=entries.find(f=>f.scope===scope&&(isReusable(f,now)||f.state==='loading'))
 if(force&&current){entries=entries.filter(f=>f.id!==current!.id);current=undefined}
 if(current){
  current={...current,title,lastUsed:now,refresh:current.refresh+(refresh?1:0)}
  entries=entries.map(f=>f.id===current!.id?current!:f)
 }else{
  const u=new URL(scope,window.location.origin)
  u.searchParams.set('bridge',newID);u.searchParams.set('revision',d.revision)
  current={id:newID,scope,page,title,src:u.pathname+u.search,descriptor:d,state:'loading',loadedAt:0,expiresAt:now+sessionLimit,lastUsed:now,refresh:0}
  entries.push(current)
 }
 const id=current.id
 entries=entries.filter(f=>f.id===id||isReusable(f,now))
 // Select LRU victims on a copy, but preserve DOM insertion order. Moving
 // an existing iframe node in the document can reload its browsing context.
 const keep=new Set([id,...entries.filter(f=>f.id!==id).sort((a,b)=>b.lastUsed-a.lastUsed).slice(0,maxFrames-1).map(f=>f.id)])
 return {activeID:id,entries:entries.filter(f=>keep.has(f.id))}
}

export function useAnalyticsFrames({scope,page,title,active,refreshToken,permitted}:{
 scope:string;page:FramePage;title:string;active:boolean;refreshToken:number;permitted:(page:FramePage)=>boolean
}){
 const [pool,setPool]=useState<Pool>(empty)
 const [visible,setVisible]=useState(document.visibilityState!=='hidden')
 const [error,setError]=useState('')
 const [checking,setChecking]=useState(false)
 const [revisionTick,setRevisionTick]=useState(0)
 const frames=useRef(new Map<string,HTMLIFrameElement>())
 const latest=useRef(pool);latest.current=pool
 const forceNext=useRef(false),lastRefresh=useRef(refreshToken)
 const lastAuthRetry=useRef(new Map<string,number>())
 const enabled=active&&visible&&!!scope&&permitted(page)
 const activeFrame=enabled?pool.entries.find(f=>f.id===pool.activeID&&f.scope===scope):undefined
 const allowedRef=useRef(permitted);allowedRef.current=permitted

 function send(frame:CachedFrame,active:boolean){
  if(frame.state!=='ready')return
  frames.current.get(frame.id)?.contentWindow?.postMessage({type:'analytics-embed-control',version:1,channel:frame.id,active,refresh:frame.refresh},frame.descriptor.origin)
 }
 function bind(id:string,el:HTMLIFrameElement|null){if(el)frames.current.set(id,el);else frames.current.delete(id)}
 function loaded(id:string){setPool(p=>({...p,entries:p.entries.map(f=>f.id===id?{...f,loadedAt:Date.now(),state:f.state==='ready'&&f.loadedAt?'expired':f.state}:f)}))}
 function reissue(){forceNext.current=true;setRevisionTick(v=>v+1)}
 useEffect(()=>{
  const onVisibility=()=>setVisible(document.visibilityState!=='hidden')
  const onHide=()=>{for(const f of latest.current.entries)send(f,false);setPool(empty())}
  const onShow=(e:PageTransitionEvent)=>{if(e.persisted){setPool(empty());setRevisionTick(v=>v+1)}}
  document.addEventListener('visibilitychange',onVisibility)
  window.addEventListener('pagehide',onHide);window.addEventListener('pageshow',onShow)
  return()=>{document.removeEventListener('visibilitychange',onVisibility);window.removeEventListener('pagehide',onHide);window.removeEventListener('pageshow',onShow)}
 },[])
 // Fail closed across route, site, or permission changes. Keep only ready,
 // unexpired documents hidden; never keep an uncooperative legacy frame.
 useLayoutEffect(()=>{
  setPool(p=>{
   const now=Date.now()
   return {activeID:null,entries:p.entries.filter(f=>isReusable(f,now)&&permitted(f.page))}
  })
 },[scope,enabled,page])
 // Each activation is checked against current ops permissions and current
 // station config. This inexpensive request does not call the analytics PG.
 useEffect(()=>{
  if(!enabled){setChecking(false);lastRefresh.current=refreshToken;return}
  let stopped=false,inflight=false
  const controller=new AbortController()
  const force=forceNext.current;forceNext.current=false
  const refresh=lastRefresh.current!==refreshToken;lastRefresh.current=refreshToken
  async function verify(first:boolean){
   if(inflight||stopped)return
   inflight=true
   if(first)setChecking(true)
   try{
    const u=new URL(scope,window.location.origin);u.searchParams.set('describe','1')
    const d=await getJSON<FrameDescriptor>(u.pathname+u.search,{signal:controller.signal,cache:'no-store'})
    if(!validDescriptor(d))throw Error('分析站会话描述无效')
    if(stopped||controller.signal.aborted)return
    const now=Date.now(),id=randomID()
    setPool(p=>{
     const current=p.entries.find(f=>f.id===p.activeID&&f.scope===scope)
     // Periodic local checks must not retry a failed/legacy document or
     // recreate a healthy loading document. Config changes still replace it.
     if(!first&&current&&current.descriptor.revision===d.revision&&current.descriptor.origin===d.origin&&(current.state==='legacy'||current.state==='failed'))return p
     return activateFrame(p,scope,page,title,d,now,id,first&&force,first&&refresh)
    })
    setError('')
   }catch(e){
    if(stopped||controller.signal.aborted)return
    // A revoked page or invalid station must not reveal stale content.
    setPool(p=>({activeID:null,entries:p.entries.filter(f=>f.scope!==scope&&isReusable(f,Date.now())&&allowedRef.current(f.page))}))
    setError(describeError(e)||'分析站会话校验失败，请重新签发')
   }finally{inflight=false;if(!stopped&&first)setChecking(false)}
  }
  void verify(true)
  const timer=window.setInterval(()=>void verify(false),60000)
  return()=>{stopped=true;controller.abort();clearInterval(timer)}
 },[enabled,scope,page,title,refreshToken,revisionTick])
 useEffect(()=>{
  function receive(e:MessageEvent){
   const m=e.data
   if(!m||m.type!=='analytics-embed-event'||m.version!==1||typeof m.channel!=='string')return
   const entry=latest.current.entries.find(f=>f.id===m.channel)
   if(!entry||e.origin!==entry.descriptor.origin||e.source!==frames.current.get(entry.id)?.contentWindow||!allowedRef.current(entry.page))return
   const now=Date.now()
   if(m.event==='ready'){
    if(entry.state!=='loading'&&entry.state!=='legacy'||typeof m.expiresIn!=='number'||!Number.isFinite(m.expiresIn)||m.expiresIn<=0||m.expiresIn>1800)return
    setPool(p=>({...p,entries:p.entries.map(f=>f.id===entry.id?{...f,state:'ready',expiresAt:now+m.expiresIn*1000}:f)}))
   }else if(m.event==='expired'||m.event==='failed'){
    setPool(p=>{
     if(p.activeID!==entry.id)return {...p,entries:p.entries.filter(f=>f.id!==entry.id)}
     return {...p,entries:p.entries.map(f=>f.id===entry.id?{...f,state:m.event==='expired'&&entry.state==='ready'?'expired':'failed'}:f)}
    })
   }
  }
  window.addEventListener('message',receive)
  const timer=window.setInterval(()=>{
   const now=Date.now()
   setPool(p=>{
    let changed=false
    const entries=p.entries.flatMap(f=>{
     if(!allowedRef.current(f.page)){changed=true;return []}
     if(f.state==='ready'&&f.expiresAt<=now){
      changed=true;return p.activeID===f.id?[{...f,state:'expired' as const}]:[]
     }
     if(f.state==='loading'&&f.loadedAt&&now-f.loadedAt>=legacyGrace){
      changed=true;return p.activeID===f.id?[{...f,state:'legacy' as const}]:[]
     }
     return [f]
    })
    return changed?{entries,activeID:entries.some(f=>f.id===p.activeID)?p.activeID:null}:p
   })
  },1000)
  return()=>{window.removeEventListener('message',receive);clearInterval(timer)}
 },[])
 useLayoutEffect(()=>{
  for(const f of pool.entries)send(f,enabled&&activeFrame?.id===f.id)
 },[pool,enabled,activeFrame?.id])
 useEffect(()=>{
  if(!activeFrame||activeFrame.state!=='expired'||!enabled)return
  const now=Date.now(),last=lastAuthRetry.current.get(scope)||0
  if(now-last<authRetryDelay){
   setPool(p=>({...p,entries:p.entries.map(f=>f.id===activeFrame.id?{...f,state:'failed'}:f)}))
   return
  }
  lastAuthRetry.current.set(scope,now)
  reissue()
 },[enabled,scope,activeFrame?.id,activeFrame?.state])
 return {entries:pool.entries,activeFrame,checking,error,bind,loaded,reissue}
}
