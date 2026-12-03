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
   res.end('<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><style>body{margin:0;padding:8px}iframe{display:block;width:min(100%,1000px);height:min(800px,calc(100vh - 96px));border:0}</style></head><body><iframe id="analytics"></iframe><script>document.getElementById("analytics").src='+JSON.stringify(target)+';</script></body></html>')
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
  // Test an actually narrow cross-origin iframe, not merely a desktop
  // page resized after mounting. The parent shell keeps its own margins.
  for(const [key,title] of [['overview','经营总览'],['rank','分类排行'],['logs','日志查询'],['bills','账单中心']]){
   target=frameURL(base.origin,await issue(parentOrigin,key),key)
   const page=await context.newPage()
   try{
    await page.setViewportSize({width:390,height:844})
    await page.goto(parentOrigin)
    const frame=page.frameLocator('#analytics')
    await frame.getByRole('heading',{name:title,exact:true}).waitFor({timeout:20000})
    if(key==='overview'){
     await frame.locator('.analytics-mobile-kpis .kpi').first().waitFor({timeout:45000})
     assert.equal(await frame.locator('.analytics-overview-mobile > .analytics-mobile-kpis .kpi').count(),8)
     await frame.getByText('更多统计指标',{exact:true}).click()
     assert.ok(await frame.locator('.analytics-mobile-secondary .kpi').first().isVisible())
    }
    if(key==='rank'){
     const row=frame.getByTestId('rank-mobile-row').first()
     await row.waitFor({timeout:45000})
     assert.ok(await row.getByTestId('rank-copy-quota').isVisible())
     assert.equal(await frame.getByTestId('rank-table').count(),0)
    }
    if(key==='logs'){
     const row=frame.getByTestId('log-mobile-row').first()
     await row.waitFor({timeout:45000})
     assert.ok(await row.getByRole('button',{name:'详情'}).isVisible())
     assert.equal(await frame.getByTestId('log-table').count(),0)
    }
    if(key==='bills'){
     await frame.getByTestId('bill-history-mobile').waitFor({timeout:45000})
     assert.ok(await frame.getByTestId('bill-scope-filters').isVisible())
    }
    const size=await frame.locator('html').evaluate(el=>({scroll:el.scrollWidth,viewport:window.innerWidth}))
    assert.ok(size.scroll<=size.viewport+1,key+': '+JSON.stringify(size))
    console.log('PASS mobile embedded '+key+' '+JSON.stringify(size))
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
