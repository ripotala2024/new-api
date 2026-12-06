// Actual built ops SPA, isolated mock cross-origin analytics documents.
// Real ticket/PG/Redis integration is tested separately by analytics-site.
import assert from 'node:assert/strict'
import http from 'node:http'
import https from 'node:https'
import {execFileSync} from 'node:child_process'
import {mkdtemp,readFile,rm} from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import {createRequire} from 'node:module'
import {test} from 'node:test'

const require=createRequire(path.join(process.env.OPS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const dist=path.resolve('ops-site/web/dist')
const titles={overview:'经营总览',rank:'分类排行',logs:'日志查询',bills:'账单中心','error-governance':'错误归因','error-overview':'错误概览'}
const stations=[{id:'a',name:'站点 A',is_default:true,analytics_configured:true},{id:'b',name:'站点 B',analytics_configured:true}]
const nav=[{group:'运营',order:1,items:Object.entries(titles).filter(([page])=>page!=='error-overview').map(([page,title])=>({id:'analytics-'+page,title,path:'/analytics/embed?page='+page,level:page==='error-governance'?'write':'read'})).concat([{id:'error-monitor',title:'错误监控',path:'/f/errmon/',level:'write'},{id:'fixture-legacy',title:'其他页面',path:'/f/fixture/',level:'read'}])}]
const origins={}
const originFor=id=>origins[id]
const listen=server=>new Promise((resolve,reject)=>{server.once('error',reject);server.listen(0,'127.0.0.1',()=>resolve(server.address().port))})
const close=server=>new Promise(resolve=>{server.close(resolve);server.closeAllConnections?.()})
const eventually=async(fn,timeout=10000)=>{
 const end=Date.now()+timeout
 while(Date.now()<end){if(await fn())return;await new Promise(r=>setTimeout(r,80))}
 throw Error('condition did not become true')
}
test('retain actual iframe DOM, isolate scopes, refresh data, expire and bound LRU',async()=>{
 let server,browser,page,tmp
 const children=[]
 let parentOrigin='',issued=[],dingTalkMode=false,monitorReader=false
 const revisions={a:'a'.repeat(64),b:'b'.repeat(64)}
 try{
  tmp=await mkdtemp(path.join(os.tmpdir(),'ops-embed-cache-'))
  execFileSync('openssl',['req','-x509','-newkey','rsa:2048','-nodes','-days','1','-subj','/CN=localhost','-keyout',path.join(tmp,'key.pem'),'-out',path.join(tmp,'cert.pem')],{stdio:'ignore'})
  const tls={key:await readFile(path.join(tmp,'key.pem')),cert:await readFile(path.join(tmp,'cert.pem'))}
  for(const id of ['a','b']){
   const child=https.createServer(tls,(req,res)=>{
    const u=new URL(req.url,originFor(id))
    const channel=u.searchParams.get('bridge')
    res.writeHead(200,{'Content-Type':'text/html','Cache-Control':'no-store'})
    res.end('<!doctype html><input aria-label="draft">'+
     (dingTalkMode?'<div style="height:1800px">Scrollable analytics fixture</div><p id="bottom">End of analytics</p>':'')+'<script>'+
     'window.active=false;window.refresh=0;window.boot=Math.random();const ch='+JSON.stringify(channel)+';const origin='+JSON.stringify(parentOrigin)+';'+
     'window.addEventListener("message",e=>{if(e.source===parent&&e.origin===origin&&e.data?.channel===ch&&e.data.type==="analytics-embed-control"){window.active=e.data.active;window.refresh=e.data.refresh}});'+
     'window.expire=()=>parent.postMessage({type:"analytics-embed-event",version:1,channel:ch,event:"expired"},origin);'+
     'parent.postMessage({type:"analytics-embed-event",version:1,channel:ch,event:"ready",expiresIn:1800},origin);</script>')
   })
   children.push(child);origins[id]='https://127.0.0.1:'+await listen(child)
  }
  server=http.createServer(async(req,res)=>{
   const url=new URL(req.url,parentOrigin||'http://localhost')
   function json(value,status=200){res.writeHead(status,{'Content-Type':'application/json','Cache-Control':'no-store'});res.end(JSON.stringify(value))}
   if(url.pathname==='/api/nav')return json(monitorReader?[{group:'日志与监控',order:1,items:[{id:'error-monitor',title:'错误监控',path:'/f/errmon/',level:'read'}]}]:nav)
   if(url.pathname==='/api/me')return json({username:monitorReader?'monitor-reader':'fixture',real_name:'Fixture',role_name:monitorReader?'只读监控':'admin',is_super_admin:!monitorReader,perms:monitorReader?{errmon:'read','error-monitor':'read'}:{...Object.fromEntries(nav[0].items.map(x=>[x.id,x.level])),errmon:'write',latmon:'write',billingalert:'write'},has_linked_sites:false,has_ops_sites:false,is_dingtalk_webview:dingTalkMode})
   if(url.pathname==='/api/stations')return json({stations})
   if(url.pathname==='/api/session/keepalive')return json({ok:true})
   if(url.pathname==='/analytics/embed'){
    const id=url.searchParams.get('station')||'a',p=url.searchParams.get('page')||'overview'
    const revision=revisions[id]
    if(monitorReader&&p!=='error-overview')return json({error:'forbidden'},403)
    if(!revision||!titles[p])return json({error:'invalid scope'},400)
    if(url.searchParams.get('describe')==='1')return json({origin:originFor(id),station_id:id,revision})
    if(url.searchParams.get('revision')!==revision)return json({error:'revision changed'},409)
    const bridge=url.searchParams.get('bridge')
    issued.push({id,p,bridge})
    res.writeHead(303,{Location:originFor(id)+'/?'+new URLSearchParams({page:p,bridge})});return res.end()
   }
   if(url.pathname==='/f/fixture/'){res.writeHead(200,{'Content-Type':'text/html'});return res.end('<p>other page</p>')}
   if(url.pathname.startsWith('/api/'))return json({})
   const name=url.pathname==='/app/'?'index.html':url.pathname.replace(/^\/app\//,'')
   try{
    const file=path.resolve(dist,name)
    if(!file.startsWith(dist+path.sep))throw Error('bad path')
    const bytes=await readFile(file)
    res.writeHead(200,{'Content-Type':name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':'text/html'})
    res.end(bytes)
   }catch{res.writeHead(404);res.end()}
  })
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve))
  parentOrigin='http://127.0.0.1:'+server.address().port
  browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
  const context=await browser.newContext({viewport:{width:390,height:844},ignoreHTTPSErrors:true})
  page=await context.newPage()
  const errors=[];page.on('pageerror',e=>errors.push(e.message))
  const selector='iframe[data-testid="analytics-cached-frame"][aria-hidden="false"][data-frame-state="ready"]'
  const visible=page.locator(selector)
  const navigate=async p=>{
   await page.evaluate(p=>{window.location.hash=encodeURIComponent(p)},p)
   if(p.startsWith('/analytics/')){
    const wanted=new URL(p,'http://fixture').searchParams.get('page')
    await eventually(async()=>await visible.count()===1&&(await visible.getAttribute('src'))?.includes('page='+wanted))
   }
  }
  const activeDocument=async(frameLocator=visible)=>{
   await frameLocator.waitFor()
   const handle=await frameLocator.elementHandle()
   const frame=await handle.contentFrame()
   await frame.waitForFunction(()=>window.active===true)
   return frame
  }
  await page.goto(parentOrigin+'/app/#'+encodeURIComponent('/analytics/embed?page=overview'))
  const overview=await activeDocument()
  await overview.getByLabel('draft').fill('preserve me')
  const boot=await overview.evaluate(()=>window.boot)
  assert.equal(issued.length,1)
  await navigate('/analytics/embed?page=rank')
  const rank=await activeDocument()
  await overview.waitForFunction(()=>window.active===false)
  assert.equal(issued.length,2)
  await navigate('/analytics/embed?page=overview')
  const same=await activeDocument()
  assert.equal(await same.evaluate(()=>window.boot),boot,'DOM moved/reloaded instead of reused')
  assert.equal(await same.getByLabel('draft').inputValue(),'preserve me')
  assert.equal(issued.length,2)
  await rank.waitForFunction(()=>window.active===false)
  // Non-analytics pages also retain ready, sleeping frames.
  await navigate('/f/fixture/')
  await overview.waitForFunction(()=>window.active===false)
  await navigate('/analytics/embed?page=overview')
  assert.equal(await (await activeDocument()).evaluate(()=>window.boot),boot)
  assert.equal(issued.length,2)
  await page.getByTitle('刷新当前页面').click()
  await overview.waitForFunction(()=>window.refresh===1)
  assert.equal(issued.length,2,'normal refresh must not sign')
  for(const p of ['logs','bills']){await navigate('/analytics/embed?page='+p);await activeDocument()}
  assert.equal(issued.length,4)
  await page.getByRole('combobox',{name:'选择分析站对应的运营站点'}).selectOption('b')
  await eventually(async()=>await visible.count()===1&&(await visible.getAttribute('src'))?.includes('station=b'))
  await activeDocument()
  assert.equal(issued.length,5)
  assert.equal(await page.getByTestId('analytics-cached-frame').count(),4)
  assert.ok(!(await page.getByTestId('analytics-cached-frame').evaluateAll(els=>els.map(x=>x.getAttribute('src')))).some(src=>src.includes('page=rank')),'oldest rank frame should be evicted')
  await page.getByRole('combobox',{name:'选择分析站对应的运营站点'}).selectOption('a')
  await eventually(async()=>await visible.count()===1&&(await visible.getAttribute('src'))?.includes('station=a'))
  let bill=await activeDocument()
  assert.equal(issued.length,5,'return to previous site/page should reuse')
  revisions.a='c'.repeat(64)
  await page.getByTitle('刷新当前页面').click()
  await eventually(()=>issued.length===6)
  bill=await activeDocument()
  assert.equal(await page.getByTestId('analytics-cached-frame').count(),2,'old station configuration must be invalidated across cached pages')
  await bill.evaluate(()=>window.expire())
  await eventually(()=>issued.length===7)
  bill=await activeDocument()
  await bill.evaluate(()=>window.expire())
  await page.locator('iframe[data-frame-state="failed"]').waitFor()
  assert.equal(issued.length,7,'repeated auth failure must not spin')
  assert.deepEqual(errors,[])
  await navigate('/analytics/embed?page=error-governance')
  await activeDocument()
  // Regular H5 also has a viewport-sized iframe rather than desktop 600px minimum.
  await page.setViewportSize({width:390,height:640})
  await eventually(async()=>await page.evaluate(()=>{
   const frame=document.querySelector('iframe[data-testid="analytics-cached-frame"][aria-hidden="false"]')
   const bar=document.querySelector('nav[aria-label="常用入口"]')
   if(!frame||!bar)return false
   const f=frame.getBoundingClientRect(),b=bar.getBoundingClientRect()
   return f.height>150&&f.bottom<=b.top+1&&f.bottom>=b.top-16&&f.width<=innerWidth
  }))
  assert.equal(issued.at(-1).p,'error-governance')
  assert.ok(await page.getByTestId('analytics-cached-frame').count()<=4)
  await page.getByRole('navigation',{name:'常用入口'}).getByRole('button',{name:'错误监控',exact:true}).click()
  await eventually(async()=>await visible.count()===1&&(await visible.getAttribute('src'))?.includes('page=error-overview'))
  assert.equal(await page.getByRole('tab',{name:'错误概览',exact:true}).getAttribute('aria-selected'),'true')
  await context.close()

  // Actual built DingTalk shell: all four embedded pages must fill the area
  // between their toolbar and the six-item navigation, not the iframe default
  // 150px height. Keep the embedded document scrollable and its cache intact.
  dingTalkMode=true
  const mobile=await browser.newContext({viewport:{width:390,height:844},deviceScaleFactor:2,isMobile:true,hasTouch:true,ignoreHTTPSErrors:true})
  await mobile.addInitScript(()=>{
   if(window===window.top){
    window.__opsBridgeMessages=[]
    window.dd={postMessage:message=>window.__opsBridgeMessages.push(message)}
   }
  })
  page=await mobile.newPage()
  const mobileErrors=[]
  page.on('pageerror',e=>mobileErrors.push(e.message))
  const mobileFrame=page.locator(selector)
  const tabbar=page.getByTestId('ding-miniapp-tabbar')
  const checkLayout=async()=>{
   await mobileFrame.waitFor()
   await tabbar.waitFor()
   await eventually(async()=>{
    const bounds=await page.evaluate(()=>{
     const frame=document.querySelector('iframe[data-testid="analytics-cached-frame"][aria-hidden="false"][data-frame-state="ready"]')
     const toolbar=document.querySelector('.ding-miniapp-analytics-toolbar')
     const nav=document.querySelector('[data-testid="ding-miniapp-tabbar"]')
     if(!frame||!toolbar||!nav)return null
     const f=frame.getBoundingClientRect(),t=toolbar.getBoundingClientRect(),n=nav.getBoundingClientRect()
     return {top:f.top,bottom:f.bottom,height:f.height,width:f.width,toolbarBottom:t.bottom,navTop:n.top,navBottom:n.bottom,viewportHeight:window.innerHeight,viewportWidth:window.innerWidth}
    })
    if(!bounds)return false
    const available=bounds.navTop-bounds.toolbarBottom
    return available>0 && bounds.height>=available-24 &&
     bounds.top>=bounds.toolbarBottom-1 && bounds.top<=bounds.toolbarBottom+16 &&
     bounds.bottom<=bounds.navTop+1 && bounds.bottom>=bounds.navTop-16 &&
     bounds.width>=bounds.viewportWidth-24 && Math.abs(bounds.navBottom-bounds.viewportHeight)<=2
   })
   assert.equal(await tabbar.getByRole('button').count(),6)
   assert.equal(await page.getByRole('navigation',{name:'常用入口'}).count(),0)
  }
  const openMobile=async p=>{
   await page.evaluate(p=>{window.location.hash=encodeURIComponent('/analytics/embed?page='+p)},p)
   await eventually(async()=>await mobileFrame.count()===1&&(await mobileFrame.getAttribute('src'))?.includes('page='+p))
   await checkLayout()
   const handle=await mobileFrame.elementHandle()
   const frame=await handle.contentFrame()
   await frame.waitForFunction(()=>window.active===true)
   return frame
  }
  await page.goto(parentOrigin+'/app/?client=dingtalk#'+encodeURIComponent('/analytics/embed?page=overview'))
  let mobileOverview=await openMobile('overview')
  await page.waitForFunction(()=>window.__opsBridgeMessages.some(message=>message.type==='ops-web-ready-v1'))
  assert.ok(await page.evaluate(()=>window.__opsBridgeMessages.every(message=>Object.keys(message).length===1&&message.type==='ops-web-ready-v1')),'ready bridge must never contain credentials or business data')
  const mobileBoot=await mobileOverview.evaluate(()=>window.boot)
  assert.ok(await mobileOverview.evaluate(()=>document.documentElement.scrollHeight>window.innerHeight),'embedded analytics must scroll inside the full-height frame')
  await mobileOverview.evaluate(()=>window.scrollTo(0,document.documentElement.scrollHeight))
  await mobileOverview.waitForFunction(()=>window.scrollY>0)
  for(const p of ['logs','rank','bills'])await openMobile(p)
  await tabbar.getByRole('button',{name:'分析',exact:true}).click()
  await eventually(async()=>await mobileFrame.count()===1&&(await mobileFrame.getAttribute('src'))?.includes('page=logs'))
  await checkLayout()
  const analysisTabs=page.getByRole('tablist',{name:'移动端分析分类'})
  assert.deepEqual(await analysisTabs.getByRole('tab').allTextContents(),['日志查询','分类排行'])
  const logsDoc=await activeDocument(mobileFrame),logsBoot=await logsDoc.evaluate(()=>window.boot)
  await analysisTabs.getByRole('tab',{name:'分类排行'}).click()
  await eventually(async()=>await mobileFrame.count()===1&&(await mobileFrame.getAttribute('src'))?.includes('page=rank'))
  await checkLayout()
  assert.equal(await tabbar.getByRole('button',{name:'分析',exact:true}).getAttribute('aria-current'),'page')
  await analysisTabs.getByRole('tab',{name:'日志查询'}).click()
  await eventually(async()=>await mobileFrame.count()===1&&(await mobileFrame.getAttribute('src'))?.includes('page=logs'))
  assert.equal(await (await activeDocument(mobileFrame)).evaluate(()=>window.boot),logsBoot)
  mobileOverview=await openMobile('overview')
  assert.equal(await mobileOverview.evaluate(()=>window.boot),mobileBoot,'layout changes must not reload cached iframe')
  const beforeResize=issued.length
  for(const viewport of [{width:360,height:640},{width:844,height:390},{width:390,height:844}]){
   await page.setViewportSize(viewport)
   await checkLayout()
   assert.equal(await mobileOverview.evaluate(()=>window.boot),mobileBoot,'resize must retain iframe document')
  }
  assert.equal(issued.length,beforeResize,'viewport resize must not reissue analytics credentials')
  await tabbar.getByRole('button',{name:'更多',exact:true}).click()
  await page.getByTestId('ding-miniapp-more').waitFor()
  assert.equal(await mobileFrame.isVisible(),false)
  await tabbar.getByRole('button',{name:'经营总览',exact:true}).click()
  mobileOverview=await openMobile('overview')
  assert.equal(await mobileOverview.evaluate(()=>window.boot),mobileBoot)
  assert.equal(issued.length,beforeResize)
  await tabbar.getByRole('button',{name:'更多',exact:true}).click()
  await page.getByTestId('ding-miniapp-more').getByRole('button',{name:/错误归因/}).click()
  await openMobile('error-governance')
  assert.equal(issued.at(-1).p,'error-governance')
  await tabbar.getByRole('button',{name:'错误监控',exact:true}).click()
  await eventually(async()=>await mobileFrame.count()===1&&(await mobileFrame.getAttribute('src'))?.includes('page=error-overview'))
  await checkLayout()
  assert.equal(await tabbar.getByRole('button',{name:'错误监控',exact:true}).getAttribute('aria-current'),'page')
  const monitoringTabs=page.getByRole('tablist',{name:'错误监控分类'})
  assert.deepEqual(await monitoringTabs.getByRole('tab').allTextContents(),['错误概览','报错监控','延迟预警','扣费异常'])
  assert.equal(await monitoringTabs.getByRole('tab',{name:'错误概览',exact:true}).getAttribute('aria-selected'),'true')
  const errorDoc=await activeDocument(mobileFrame)
  const errorBoot=await errorDoc.evaluate(()=>window.boot)
  await tabbar.getByRole('button',{name:'经营总览',exact:true}).click()
  // A hidden iframe may stop animation frames while it handles deactivation.
  await errorDoc.waitForFunction(()=>window.active===false,undefined,{polling:100})
  await tabbar.getByRole('button',{name:'错误监控',exact:true}).click()
  await eventually(async()=>await mobileFrame.count()===1&&(await mobileFrame.getAttribute('src'))?.includes('page=error-overview'))
  assert.equal(await (await activeDocument(mobileFrame)).evaluate(()=>window.boot),errorBoot,'monitoring overview must reuse its own scoped frame')
  assert.deepEqual(mobileErrors,[])
  await mobile.close()

  // A DingTalk operator with only errmon read has no analytics navigation
  // entry and no root governance permission. The overview must still mount.
  monitorReader=true
  const reader=await browser.newContext({viewport:{width:390,height:844},isMobile:true,hasTouch:true,ignoreHTTPSErrors:true})
  page=await reader.newPage()
  await page.goto(parentOrigin+'/app/?client=dingtalk#'+encodeURIComponent('/miniapp/more'))
  const readerBar=page.getByTestId('ding-miniapp-tabbar')
  await readerBar.getByRole('button',{name:'错误监控',exact:true}).click()
  const readerFrame=page.locator(selector)
  await eventually(async()=>await readerFrame.count()===1&&(await readerFrame.getAttribute('src'))?.includes('page=error-overview'))
  const readerTabs=page.getByRole('tablist',{name:'错误监控分类'})
  assert.deepEqual(await readerTabs.getByRole('tab').allTextContents(),['错误概览','报错监控'])
  assert.equal(await readerTabs.getByRole('tab',{name:'错误概览'}).getAttribute('aria-selected'),'true')
  assert.equal(await readerBar.getByRole('button',{name:'错误监控',exact:true}).getAttribute('aria-current'),'page')
  await readerBar.getByRole('button',{name:'更多',exact:true}).click()
  const readerMore=page.getByTestId('ding-miniapp-more')
  await readerMore.waitFor()
  assert.equal(await readerMore.getByRole('button',{name:/错误归因/}).count(),0)
  await reader.close()
 }catch(error){
  console.error('Issued fixture scopes:',JSON.stringify(issued.map(({id,p})=>({id,p}))))
  if(page){console.error('Parent text:',(await page.locator('body').innerText().catch(()=>'' )).slice(0,1800));console.error('Frame states:',await page.getByTestId('analytics-cached-frame').evaluateAll(els=>els.map(el=>({state:el.dataset.frameState,hidden:el.getAttribute('aria-hidden')}))).catch(()=>[]));console.error('Frame origins:',page.frames().map(f=>{try{return new URL(f.url()).origin}catch{return 'unavailable'}}))}
  throw error
 }finally{
  await browser?.close()
  if(server)await close(server)
  for(const child of children)await close(child)
  if(tmp)await rm(tmp,{recursive:true,force:true})
 }
})
