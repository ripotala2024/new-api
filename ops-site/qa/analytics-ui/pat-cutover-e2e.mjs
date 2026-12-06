// Real three-service acceptance. NEVER run against production or shared data.
// No screenshots, browser traces, request/response dumps, or raw error strings.
import {createHash} from 'node:crypto'
import {execFileSync} from 'node:child_process'
import {createRequire} from 'node:module'
import path from 'node:path'

let stage='configuration'
const ensure=(ok)=>{if(!ok)throw new Error('acceptance assertion failed')}
const env=(name)=>{const v=process.env[name];ensure(v);return v}
const cfg=(name)=>env('PAT_EMBED_E2E_'+name)
const origin=(name)=>{
  const u=new URL(cfg(name))
  ensure(!u.username&&!u.password&&!u.search&&!u.hash&&u.pathname==='/')
  ensure(u.protocol==='https:'||(u.protocol==='http:'&&['localhost','127.0.0.1','[::1]'].includes(u.hostname)))
  return u.origin
}
const posInt=(v)=>{ensure(/^[1-9][0-9]*$/.test(v)&&Number.isSafeInteger(Number(v)));return Number(v)}
const safeID=(v)=>{ensure(typeof v==='string'&&/^[a-zA-Z0-9_-]+$/.test(v));return v}
const sleep=(ms)=>new Promise(resolve=>setTimeout(resolve,ms))
let browser
try {
  ensure(cfg('ACK')==='isolated-retired-fixture')
  const main=origin('NEW_API'),ops=origin('OPS'),analytics=origin('ANALYTICS')
  ensure(new Set([main,ops,analytics]).size===3)
  // The current station registry accepts HTTPS analytics targets only.
  // Never bypass that policy to get an isolated test to pass.
  ensure(new URL(analytics).protocol==='https:')
  const uid=posInt(cfg('UID')),readPAT=cfg('READ_PAT'),writePAT=cfg('WRITE_PAT'),legacy=cfg('LEGACY_SK')
  ensure(readPAT.startsWith('nap_')&&writePAT.startsWith('nap_')&&readPAT!==writePAT&&!legacy.startsWith('nap_'))
  const readStation=safeID(cfg('READ_STATION')),writeStation=safeID(cfg('WRITE_STATION'))
  ensure(readStation!==writeStation)
  const date=cfg('BILL_DATE'),billUser=posInt(cfg('BILL_USER_ID'))
  ensure(/^\d{4}-\d{2}-\d{2}$/.test(date)&&Number.isFinite(Date.parse(date)))
  const pgService=safeID(cfg('PG_SERVICE'))
  // The fixture service definition is authoritative. Inherited PGHOST,
  // PGDATABASE, PGUSER, PGOPTIONS, etc. could otherwise query another DB.
  // Do not expose the test's PATs or login passwords to the psql process.
  const pgEnv=Object.fromEntries(Object.entries(process.env).filter(([k])=>
    !k.startsWith('PAT_EMBED_E2E_')&&(!k.startsWith('PG')||['PGSERVICEFILE','PGPASSFILE'].includes(k))))
  pgEnv.PGCONNECT_TIMEOUT='5'
  pgEnv.PGOPTIONS='-c default_transaction_read_only=on'
  const require=createRequire(path.join(env('OPS_BROWSER_MODULE_DIR'),'package.json'))
  const {chromium}=require('playwright-core')
  const api='/api/analytics/v1'
  const auth=(pat,id=uid)=>({'Authorization':'Bearer '+pat,'New-Api-User':String(id)})
  async function request(base,route,expected,{method='GET',headers={},body}={}){
    const res=await fetch(base+route,{method,headers:{...headers,...(body===undefined?{}:{'Content-Type':'application/json'})},body:body===undefined?undefined:JSON.stringify(body),redirect:'manual',signal:AbortSignal.timeout(30000)})
    ensure(expected.includes(res.status))
    return res
  }
  const json=async(...args)=>(await request(...args)).json()
  const ajson=(route,expected,options={})=>json(analytics,api+route,expected,{...options,headers:{'X-Analytics-Action':'1',...options.headers}})
  const pass=(name)=>console.log('PASS '+name)
  const receipts=(pat,page,write)=>{
    // Fixture evidence: prove the real Ops request used the same PAT as
    // the direct management API, rather than a second hidden credential.
    const fingerprint=createHash('sha256').update(pat).digest('hex')
    const sql="BEGIN READ ONLY; SELECT hash FROM public.analytics_embed_grants WHERE token_ref='"+fingerprint+"' AND user_id="+uid+" AND page='"+page+"' AND bill_write="+(write?'true':'false')+" AND parent='"+ops.replaceAll("'","''")+"'; COMMIT;"
    const output=execFileSync('psql',['-X','-qAt','-v','ON_ERROR_STOP=1','-d','service='+pgService],{input:sql,encoding:'utf8',env:pgEnv,timeout:10000,stdio:['pipe','pipe','pipe']})
    return new Set(output.split(/\r?\n/).filter(v=>/^[0-9a-f]{64}$/.test(v)))
  }

  stage='management API and retirement'
  for(const pat of [readPAT,writePAT]){
    const data=await json(main,'/api/log/?p=1&page_size=1',[200],{headers:auth(pat)})
    ensure(data.success===true)
  }
  const old=await json(main,'/api/log/?p=1&page_size=1',[401],{headers:auth(legacy)})
  ensure(old.code==='ACCESS_TOKEN_LEGACY_RETIRED')
  const spec={page:'bills',parent_origin:ops,bill_write:true}
  await json(main,'/api/analytics/embed/grant',[403],{method:'POST',headers:auth(readPAT),body:spec})
  await json(main,'/api/analytics/embed/grant',[401,403],{method:'POST',headers:auth(readPAT,uid+1),body:{...spec,bill_write:false}})
  for(const credential of [legacy,readPAT]){
    await ajson('/embed/ticket',[403],{method:'POST',headers:auth(credential),body:{...spec,bill_write:false}})
  }
  pass(stage)

  stage='real authority receipt and ticket replay fences'
  const grantSpec={...spec,bill_write:false}
  // A real issuer, not a SQL-inserted mock receipt. Verify that root role
  // cannot widen log:read to a privileged page or an Analytics bill write.
  for(const page of ['error-overview','error-governance','error-alert-delivery']){
    await json(main,'/api/analytics/embed/grant',[403],{method:'POST',headers:auth(readPAT),body:{...grantSpec,page}})
  }
  const minted=await json(main,'/api/analytics/embed/grant',[200],{method:'POST',headers:auth(readPAT),body:grantSpec})
  ensure(minted.success===true&&/^aeg_[0-9a-f]{64}$/.test(minted.data?.grant))
  const receipt=minted.data.grant
  const ticket=async(body,expected=[403],id=uid)=>ajson('/embed/ticket',expected,{method:'POST',headers:auth(receipt,id),body})
  await ticket(grantSpec,[403],uid+1)
  await ticket({...grantSpec,page:'logs'})
  await ticket({...grantSpec,parent_origin:'https://wrong-parent.invalid'})
  await ticket({...grantSpec,bill_write:true})
  const issued=await ticket(grantSpec,[200])
  ensure(typeof issued.frame==='string'&&typeof issued.ticket==='string')
  const exchanged=await ajson('/embed/session',[200],{method:'POST',body:{skey:issued.ticket,frame:issued.frame,page:'bills'}})
  ensure(exchanged.role==='embed-readonly'&&typeof exchanged.session==='string')
  const receiptReplay=await ticket(grantSpec,[401])
  ensure(receiptReplay.error==='EMBED_SOURCE_GRANT_USED')
  const ticketReplay=await ajson('/embed/session',[401],{method:'POST',body:{skey:issued.ticket,frame:issued.frame,page:'bills'}})
  ensure(ticketReplay.error==='EMBED_TICKET_USED')
  const readonlyHeaders={'X-Analytics-Embed':'1','X-Analytics-Embed-Frame':issued.frame,'X-Analytics-Embed-Session':exchanged.session}
  ensure((await ajson('/me',[200],{headers:readonlyHeaders})).role==='embed-readonly')
  await ajson('/bills',[403],{method:'POST',headers:readonlyHeaders,body:{}})
  pass(stage)

  browser=await chromium.launch({executablePath:env('CHROME_BIN'),headless:true,args:['--no-sandbox']})
  async function login(prefix){
    const context=await browser.newContext({viewport:{width:1440,height:900},locale:'zh-CN',timezoneId:'Asia/Shanghai'})
    const page=await context.newPage()
    await page.goto(ops+'/login?return='+encodeURIComponent('/app/'))
    await page.fill('input[name="user"]',cfg(prefix+'_USER'))
    await page.fill('input[name="password"]',cfg(prefix+'_PASSWORD'))
    await Promise.all([page.waitForURL(u=>u.origin===ops&&u.pathname!=='/login'),page.click('button[type="submit"]')])
    await page.close()
    return context
  }
  const titles={overview:'经营总览',logs:'日志查询',rank:'分类排行',bills:'账单中心'}
  const reader=await login('READER'),writer=await login('WRITER')
  async function embedded(context,station,pat,key,writable){
    const before=receipts(pat,key,writable)
    const page=await context.newPage()
    const role=writable?'embed-bill-write':'embed-readonly'
    const business=async(res)=>{
      const u=new URL(res.url())
      if(u.origin!==analytics||res.status()!==200)return false
      const p=u.pathname
      if(key==='bills'&&p===api+'/bills')return Array.isArray(await res.json())
      if(key==='logs'&&p.startsWith(api+'/queries/')&&p.endsWith('/logs'))return (await res.json()).data!=null
      if((key==='overview'||key==='rank')&&(p===api+'/query-jobs'||p.startsWith(api+'/query-jobs/'))){
        // Cache hits are returned synchronously by POST /query-jobs (200);
        // cold queries complete via GET /query-jobs/{id} (200).
        const j=await res.json()
        return j.state==='success'&&j.result!=null&&(key==='overview'?j.operation==='statistics':['rankings','ranking'].includes(j.operation))
      }
      return false
    }
    try{
      const matches=(res,p)=>new URL(res.url()).origin===analytics&&new URL(res.url()).pathname===api+p&&res.status()===200
      // The source grant is short-lived (60s) and cleaned independently of
      // expensive business queries. Capture evidence immediately on exchange.
      const exchangeEvidence=page.waitForResponse(r=>matches(r,'/embed/session'),{timeout:90000}).then(async exchange=>{
        ensure((await exchange.json()).role===role)
        ensure([...receipts(pat,key,writable)].some(h=>!before.has(h)))
      })
      const [,me]=await Promise.all([
        exchangeEvidence,
        page.waitForResponse(r=>matches(r,'/me'),{timeout:90000}),
        page.waitForResponse(business,{timeout:90000}),
        page.goto(ops+'/app/#'+encodeURIComponent('/analytics/embed?page='+key+'&station='+station)),
      ])
      ensure((await me.json()).role===role)
      const frame=page.locator('iframe[data-testid="analytics-cached-frame"][aria-hidden="false"][data-frame-state="ready"]')
      await frame.waitFor({state:'visible',timeout:90000})
      ensure(new URL((await frame.getAttribute('src')),ops).searchParams.get('station')===station)
      const child=await (await frame.elementHandle()).contentFrame()
      ensure(child&&new URL(child.url()).origin===analytics)
      await child.getByRole('heading',{name:titles[key],exact:true}).waitFor({state:'visible',timeout:90000})
      const sent=await me.request().allHeaders()
      const headers=Object.fromEntries(['x-analytics-embed','x-analytics-embed-frame','x-analytics-embed-session'].map(k=>[k,sent[k]]))
      ensure(Object.values(headers).every(Boolean))
      return headers
    }finally{await page.close()}
  }
  let read
  for(const key of Object.keys(titles)){
    stage='real browser read station '+key
    const headers=await embedded(reader,readStation,readPAT,key,false)
    if(key==='bills')read=headers
    pass(stage)
  }
  stage='Ops read role with write PAT'
  const readWithWritePAT=await embedded(reader,writeStation,writePAT,'bills',false)
  pass(stage)
  stage='Ops writer with read PAT'
  const denied=await writer.request.get(ops+'/analytics/embed?page=bills&station='+readStation,{maxRedirects:0})
  ensure(denied.status()===502&&(await denied.text()).includes('EMBED_SOURCE_GRANT_DENIED'))
  pass(stage)
  stage='Ops writer with write PAT'
  const write=await embedded(writer,writeStation,writePAT,'bills',true)
  pass(stage)

  stage='read-only bill preview and writer positive control'
  const scope={snapshot_id:'latest',start_date:date,end_date:date,user_id:billUser}
  const preview=await ajson('/bills/preview',[202],{headers:read,method:'POST',body:scope})
  const previewID=safeID(preview.id)
  let pre
  for(let i=0;i<120;i++){
    const result=await ajson('/query-jobs/'+previewID+(preview.waiter_id?'?waiter_id='+encodeURIComponent(preview.waiter_id):''),[200],{headers:read})
    if(result.state==='success'){pre=result.result;break}
    ensure(['queued','running'].includes(result.state))
    await sleep(1000)
  }
  ensure(pre&&pre.snapshot_id&&pre.scope_hash&&pre.rows>0&&pre.incomplete===false)
  const create={...scope,snapshot_id:pre.snapshot_id,scope_hash:pre.scope_hash,preview_job_id:previewID,confirm:true,preview_confirmed:true}
  for(const headers of [read,readWithWritePAT])await ajson('/bills',[403],{headers,method:'POST',body:create})
  // Fresh fixture only: never operate on a reused or preexisting bill.
  const created=await ajson('/bills',[202],{headers:write,method:'POST',body:create})
  ensure(created.reused===false)
  const billID=safeID(created.job.id),billPath='/bills/'+billID
  let bill
  for(let i=0;i<180;i++){
    bill=await ajson(billPath,[200],{headers:read})
    if(bill.state==='succeeded')break
    ensure(['pending','running'].includes(bill.state))
    await sleep(1000)
  }
  ensure(bill.state==='succeeded'&&bill.rows>0&&bill.artifacts?.length>0)
  const artifact=safeID(bill.artifacts[0].id)
  const download=await request(analytics,api+billPath+'/artifacts/'+artifact,[200],{headers:read})
  ensure((await download.arrayBuffer()).byteLength>0)
  pass(stage)

  stage='read-only bill mutation fences'
  for(const headers of [read,readWithWritePAT]){
    for(const suffix of ['/cancel','/void'])await ajson(billPath+suffix,[403],{headers,method:'POST',body:{}})
    await ajson(billPath,[403],{headers,method:'DELETE'})
  }
  ensure((await ajson(billPath,[200],{headers:read})).state==='succeeded')
  pass(stage)

  stage='writer void and delete isolated test bill'
  ensure((await ajson(billPath+'/void',[200],{headers:write,method:'POST',body:{}})).state==='voided')
  ensure((await ajson(billPath,[200],{headers:write,method:'DELETE'})).deleted===true)
  pass(stage)
  console.log('PASS real three-service PAT cutover core scenario')
}catch{
  // Do not print exception messages: Playwright may include full ticket URLs.
  console.error('FAIL '+stage+' (inspect only isolated service logs after redacting credentials)')
  process.exitCode=1
}finally{
  if(browser)await browser.close().catch(()=>{process.exitCode=1})
}
