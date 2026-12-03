import {useSyncExternalStore} from 'react'

// An opt-in lifecycle channel. No tokens, results, credentials or query
// parameters are transmitted to the parent; both directions bind to the
// exact WindowProxy, origin and per-frame random correlation ID.
const params=new URLSearchParams(window.location.search)
const channel=params.get('bridge')||''
function signedFrameParent():string{
 try{
  const body=(params.get('frame')||'').split('.')[0]
  const claims=JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(body.replace(/-/g,'+').replace(/_/g,'/')),c=>c.charCodeAt(0))))
  const parent=String(claims.parent||'')
  const url=new URL(parent)
  return url.origin===parent&&['https:','http:'].includes(url.protocol)?parent:''
 }catch{return ''}
}
// The server verifies the frame signature and sets frame-ancestors. Reading
// the parent claim here only selects the message destination, not auth.
const parentOrigin=signedFrameParent()
export const managedEmbed=params.get('embed')==='1'&&window.parent!==window&&/^[a-f0-9]{32}$/i.test(channel)&&!!parentOrigin
type Lifecycle={active:boolean;refresh:number}
let state:Lifecycle={active:!managedEmbed,refresh:0}
const listeners=new Set<()=>void>()
let established=false
let notified=false
let expiresAt=0
const send=(event:string,extra:Record<string,unknown>={})=>{
 if(managedEmbed)window.parent.postMessage({type:'analytics-embed-event',version:1,channel,event,...extra},parentOrigin)
}
export function embedActiveNow(){return state.active}
export function announceEmbedReady(ttl:unknown){
 if(!managedEmbed)return
 const seconds=Number(ttl)
 if(!Number.isFinite(seconds)||seconds<=0||seconds>1800){send('failed');return}
 established=true;notified=false;expiresAt=Date.now()+seconds*1000
 send('ready',{expiresIn:seconds})
}
export function announceEmbedFailure(){
 if(!managedEmbed||notified)return
 notified=true
 send(established?'expired':'failed')
}
if(managedEmbed){
 window.addEventListener('message',e=>{
  if(e.source!==window.parent||e.origin!==parentOrigin)return
  const m=e.data
  if(!m||m.type!=='analytics-embed-control'||m.version!==1||m.channel!==channel||typeof m.active!=='boolean'||!Number.isSafeInteger(m.refresh)||m.refresh<state.refresh)return
  if(established&&Date.now()>=expiresAt){announceEmbedFailure();return}
  if(state.active===m.active&&state.refresh===m.refresh)return
  state={active:m.active,refresh:m.refresh};listeners.forEach(fn=>fn())
 })
}
const subscribe=(fn:()=>void)=>{listeners.add(fn);return()=>{listeners.delete(fn)}}
const getSnapshot=()=>state
export function useEmbedLifecycle(){return useSyncExternalStore(subscribe,getSnapshot,getSnapshot)}
