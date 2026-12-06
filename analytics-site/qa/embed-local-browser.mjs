import assert from 'node:assert/strict'
import http from 'node:http'
import https from 'node:https'
import {execFileSync} from 'node:child_process'
import {mkdtemp,readFile,rm} from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import {createRequire} from 'node:module'
import {test} from 'node:test'

const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const base=new URL(process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004')
const api='/api/analytics/v1'
const fixtureSK='a1111111111111111111111111111111'
const listen=server=>new Promise((resolve,reject)=>{
 server.once('error',reject);server.listen(0,'127.0.0.1',()=>resolve(server.address().port))
})
const close=server=>new Promise(resolve=>{server.close(resolve);server.closeAllConnections?.()})

async function issue(parent,page='overview'){
 const res=await fetch(new URL(api+'/embed/ticket',base),{
  method:'POST',headers:{'Content-Type':'application/json','X-Analytics-Action':'1','Authorization':'Bearer '+fixtureSK,'New-Api-User':'101'},
  body:JSON.stringify({page,parent_origin:parent})
 })
 assert.equal(res.status,200,'fixture administrator ticket should be issued')
 const grant=await res.json()
 assert.ok(grant.frame&&grant.ticket)
 return grant
}
function frameURL(target,grant,page='overview'){
 const u=new URL('/',target)
 u.search=new URLSearchParams({embed:'1',page,frame:grant.frame}).toString()
 u.hash=new URLSearchParams({skey:grant.ticket}).toString()
 return u.href
}

// Real Chromium + real signed tickets + real Redis/PG; a loopback HTTPS
// reverse proxy models WAF TLS termination. No production URLs or credentials.
test('本地 HTTP 父站可打开 HTTP 或 HTTPS 回源分析站',async()=>{
 const tmp=await mkdtemp(path.join(os.tmpdir(),'analytics-embed-tls-'))
 let browser,parent,proxy
 try{
  execFileSync('openssl',['req','-x509','-newkey','rsa:2048','-nodes','-days','1','-subj','/CN=localhost','-keyout',path.join(tmp,'key.pem'),'-out',path.join(tmp,'cert.pem')],{stdio:'ignore'})
  proxy=https.createServer({key:await readFile(path.join(tmp,'key.pem')),cert:await readFile(path.join(tmp,'cert.pem'))},(req,res)=>{
   const upstream=http.request(new URL(req.url,base),{method:req.method,headers:{...req.headers,'x-forwarded-proto':'https'}},out=>{
    res.writeHead(out.statusCode,out.headers);out.pipe(res)
   })
   upstream.on('error',()=>{res.writeHead(502);res.end()});req.pipe(upstream)
  })
  const proxyPort=await listen(proxy)
  let target=''
  parent=http.createServer((req,res)=>{
   res.setHeader('Content-Type','text/html; charset=utf-8')
   res.setHeader('Cache-Control','no-store')
   res.end('<!doctype html><iframe id="analytics" width="1000" height="800"></iframe><script>document.getElementById("analytics").src='+JSON.stringify(target)+';</script>')
  })
  const parentPort=await listen(parent)
  const parentOrigin='http://localhost:'+parentPort
  browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
  const context=await browser.newContext({ignoreHTTPSErrors:true,viewport:{width:1200,height:950}})
  for(const origin of [base.origin,'https://127.0.0.1:'+proxyPort]){
   target=frameURL(origin,await issue(parentOrigin))
   const page=await context.newPage()
   try{
    const authenticated=page.waitForResponse(res=>new URL(res.url()).pathname===api+'/me'&&res.status()===200,{timeout:20000})
    await page.goto(parentOrigin)
    const me=await authenticated
    assert.equal((await me.json()).role,'embed-readonly')
    assert.equal((await me.request().allHeaders()).cookie,undefined,'embed should not send standalone cookies')
    await page.frameLocator('#analytics').getByRole('heading',{name:'经营总览',exact:true}).waitFor({timeout:20000})
    console.log('PASS: HTTP loopback parent -> '+new URL(origin).protocol+' analytics iframe')
   }finally{await page.close()}
  }
  await context.close()
 }finally{
  await browser?.close()
  if(parent)await close(parent)
  if(proxy)await close(proxy)
  await rm(tmp,{recursive:true,force:true})
 }
})

test('托管嵌入会话休眠时暂停轮询，恢复及刷新不再次换票',async()=>{
 let browser,parent
 const bridge='1234567890abcdef1234567890abcdef'
 let target=''
 try{
  parent=http.createServer((req,res)=>{
   res.setHeader('Content-Type','text/html; charset=utf-8')
   res.end('<!doctype html><iframe id="analytics" width="1000" height="800"></iframe><script>'+
    'const frame=document.getElementById("analytics");window.events=[];const target='+JSON.stringify(target)+';const channel='+JSON.stringify(bridge)+';'+
    'window.addEventListener("message",e=>{if(e.source===frame.contentWindow&&e.origin===new URL(target).origin&&e.data?.channel===channel)window.events.push(e.data)});'+
    'window.control=(active,refresh,override)=>frame.contentWindow.postMessage({type:"analytics-embed-control",version:1,channel:override||channel,active,refresh},new URL(target).origin);frame.src=target;</script>')
  })
  const port=await listen(parent),parentOrigin='http://localhost:'+port
  const u=new URL(frameURL(base.origin,await issue(parentOrigin)));u.searchParams.set('bridge',bridge);target=u.href
  browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
  const page=await browser.newPage({viewport:{width:1200,height:950}})
  const requests=[]
  page.on('request',req=>{const u=new URL(req.url());if(u.pathname.startsWith(api))requests.push(u.pathname)})
  const total=path=>requests.filter(v=>v===api+path).length
  await page.goto(parentOrigin)
  await page.waitForFunction(()=>window.events.some(e=>e.event==='ready'),{},{timeout:20000})
  assert.equal(total('/embed/session'),1)
  assert.equal(total('/status'),0,'managed frame must wait for parent activation')
  await page.evaluate(()=>window.control(true,0,'wrong-channel'))
  await page.waitForTimeout(500)
  assert.equal(total('/status'),0,'wrong channel must not activate')
  const initial=page.waitForResponse(r=>new URL(r.url()).pathname===api+'/status'&&r.ok())
  await page.evaluate(()=>window.control(true,0))
  await initial
  const frame=page.frameLocator('#analytics')
  await frame.getByText('消耗金额（人民币）',{exact:true}).first().waitFor({timeout:45000})
  const before=total('/queries')
  await page.evaluate(()=>window.control(false,0))
  await page.waitForTimeout(300)
  const sleeping=total('/status')
  await page.waitForTimeout(6000)
  assert.equal(total('/status'),sleeping,'sleeping iframe still polls status')
  assert.equal(total('/queries'),before,'sleeping iframe started a new business query')
  const resumed=page.waitForResponse(r=>new URL(r.url()).pathname===api+'/status'&&r.ok())
  await page.evaluate(()=>window.control(true,0))
  await resumed
  assert.equal(total('/embed/session'),1)
  const refresh=page.waitForRequest(r=>new URL(r.url()).pathname===api+'/queries'&&r.method()==='POST')
  await page.evaluate(()=>window.control(true,1))
  await refresh
  assert.equal(total('/embed/session'),1,'business refresh must not exchange session again')
  const traffic=page.waitForResponse(r=>new URL(r.url()).pathname===api+'/traffic/trend'&&r.ok())
  await frame.getByRole('tab',{name:'模型调用趋势',exact:true}).click()
  await traffic
  await frame.getByTestId('traffic-chart').waitFor({timeout:20000})
  const beforeTrafficQueries=total('/queries')
  const trafficRefresh=page.waitForResponse(r=>new URL(r.url()).pathname===api+'/traffic/trend'&&r.ok())
  await page.evaluate(()=>window.control(true,2))
  await trafficRefresh
  assert.equal(total('/queries'),beforeTrafficQueries,'traffic refresh must not start a snapshot query')
  assert.equal(total('/embed/session'),1,'traffic refresh must not exchange session again')
  await frame.getByRole('tab',{name:'经营概况',exact:true}).click()
  await frame.getByText('消耗金额（人民币）',{exact:true}).first().waitFor({timeout:45000})
 }finally{await browser?.close();if(parent)await close(parent)}
})

test('narrow embedded logs show core fields and the detail scrolls without losing its close action',async()=>{
 let parent,browser,target=''
 try{
  parent=http.createServer((req,res)=>{
   res.setHeader('Content-Type','text/html; charset=utf-8')
   res.setHeader('Cache-Control','no-store')
   res.end('<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>body{margin:0}iframe{display:block;width:100%;height:470px;border:0}</style><div>运营站点</div><iframe id="analytics"></iframe><div>首页 · 监控 · 余额 · 日志</div><script>document.getElementById("analytics").src='+JSON.stringify(target)+'</script>')
  })
  const port=await listen(parent),origin='http://localhost:'+port
  target=frameURL(base.origin,await issue(origin,'logs'),'logs')
  browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
  const page=await browser.newPage({viewport:{width:390,height:640},isMobile:true,hasTouch:true})
  await page.goto(origin)
  const frame=page.frameLocator('#analytics')
  const list=frame.getByTestId('log-mobile-list')
  await list.waitFor({timeout:60000})
  const row=list.getByTestId('log-mobile-row').filter({hasText:'消费'}).first()
  await row.waitFor()
  for(const key of ['created_at','username','model_name','quota','type'])assert.ok(await row.getByTestId('log-copy-'+key).isVisible(),key)
  const tabs=frame.locator('[aria-label="日志分类"]')
  const layout=await tabs.evaluate(el=>({rows:new Set([...el.querySelectorAll('button')].map(b=>Math.round(b.getBoundingClientRect().top))).size,width:el.clientWidth,scroll:el.scrollWidth}))
  assert.equal(layout.rows,1);assert.ok(layout.scroll<=layout.width+1)
  await row.getByRole('button',{name:'详情',exact:true}).tap()
  const dialog=frame.getByRole('dialog')
  await dialog.getByTestId('request-inspector').waitFor({timeout:45000})
  const scrollBody=dialog.getByTestId('analytics-modal-body')
  await scrollBody.evaluate(el=>{el.scrollTop=el.scrollHeight})
  assert.ok(await scrollBody.evaluate(el=>el.scrollTop>0&&el.scrollHeight>el.clientHeight))
  const closeButton=dialog.getByRole('button',{name:'关闭',exact:true})
  const bounds=await closeButton.evaluate(el=>{const r=el.getBoundingClientRect();return {top:r.top,bottom:r.bottom,height:innerHeight}})
  assert.ok(bounds.top>=0&&bounds.bottom<=bounds.height,JSON.stringify(bounds))
  await closeButton.tap()
  await dialog.waitFor({state:'hidden'})
  await list.waitFor()
 }finally{await browser?.close();if(parent)await close(parent)}
})
