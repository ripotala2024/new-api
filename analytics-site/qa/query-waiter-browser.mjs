// Deterministic UI lifecycle regression. Actual sharing and cancellation
// semantics are covered by the Go tests; mock the long-running network job.
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'
import path from 'node:path'
const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
const page=await browser.newPage({viewport:{width:1440,height:1000}})
let serial=0,hold=false
const started=[],released=[],globalCancels=[]
await page.route('**/api/analytics/v1/query-jobs**',async route=>{
 const req=route.request(),url=new URL(req.url()),suffix=url.pathname.split('/query-jobs')[1]
 if(suffix===''&&req.method()==='POST'){
  if(!hold)return route.continue()
  const id='ui-job-'+(++serial),waiter=String(serial).padStart(32,'0')
  const job={id,waiter_id:waiter,operation:req.postDataJSON().operation,state:'running',phase:'prepare',done:1,total:20}
  started.push(job)
  return route.fulfill({json:job})
 }
 if(suffix.endsWith('/release')&&suffix.includes('/ui-job-')){
  released.push({id:suffix.split('/')[1],waiter:req.postDataJSON().waiter_id})
  return route.fulfill({json:{released:true}})
 }
 if(suffix.endsWith('/cancel')&&suffix.includes('/ui-job-')){globalCancels.push(suffix);return route.fulfill({json:{state:'canceled'}})}
 if(suffix.includes('/ui-job-')){
  const job=started.find(j=>'/'+j.id===suffix)
  assert.ok(job)
  assert.equal(url.searchParams.get('waiter_id'),job.waiter_id)
  return route.fulfill({json:{...job,waiter_id:undefined}})
 }
 return route.continue()
})
const eventually=async(predicate)=>{for(let i=0;i<100;i++){if(predicate())return;await new Promise(r=>setTimeout(r,100))}throw Error('UI did not release waiter')}
// Literal escape sequences in shared JSX must never appear as visible text.
const assertNoLiteralNewline=async()=>assert.equal(await page.locator('main').evaluate(el=>el.innerText.split(/\r?\n/).some(line=>line.trim()==='\\n')),false,'literal newline escape rendered in shared layout')
try{
 await page.goto(process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004')
 await page.getByLabel('管理员密码').fill(process.env.ANALYTICS_ADMIN_PASSWORD)
 const initialQuery=page.waitForRequest(r=>r.method()==='POST'&&new URL(r.url()).pathname==='/api/analytics/v1/queries')
 await page.getByRole('button',{name:'登录分析中心'}).click()
 assert.equal((await initialQuery).postDataJSON().preset,'today','initial query must use today')
 await page.getByText('消耗金额（人民币）',{exact:true}).first().waitFor({timeout:60000})
 await assertNoLiteralNewline()
 hold=true
 await page.getByRole('button',{name:'分类排行',exact:true}).click()
 await page.getByTestId('query-job-progress').waitFor()
 await eventually(()=>started.length===1)
 await assertNoLiteralNewline()
 await page.getByRole('button',{name:'经营总览',exact:true}).click()
 await eventually(()=>released.some(v=>v.id===started[0].id))
 // Navigation refreshes the existing overview without hiding it.
 await eventually(()=>started.length===2&&released.some(v=>v.id===started[0].id&&v.waiter===started[0].waiter_id))
 await page.getByRole('button',{name:'取消刷新',exact:true}).waitFor()
 await assertNoLiteralNewline()
 const old=page.getByTestId('analysis-results')
 await old.getByText('消耗金额（人民币）',{exact:true}).first().waitFor()
 assert.equal(await old.evaluate(el=>el.inert),false,'retained result must remain interactive')
 assert.equal(await page.getByRole('button',{name:'查询',exact:true}).isEnabled(),true,'retained refresh locked filters')
 assert.ok(!released.some(v=>v.id===started[1].id))
 await page.getByRole('button',{name:'取消刷新',exact:true}).click()
 await eventually(()=>released.some(v=>v.id===started[1].id&&v.waiter===started[1].waiter_id))
 assert.equal(globalCancels.length,0,'page canceled an entire shared job')
 await page.getByRole('button',{name:'日志查询',exact:true}).click()
 await page.getByRole('heading',{name:'日志查询',exact:true}).waitFor()
 await assertNoLiteralNewline()
 // First page automatically starts exactly one count. Changing page size
 // retains its waiter and does not submit another count for the same query.
 await page.getByRole('button',{name:'取消统计',exact:true}).waitFor()
 const countJobs=()=>started.filter(j=>j.operation==='log-count')
 await eventually(()=>countJobs().length===1)
 const firstCount=countJobs()[0]
 const resized=page.waitForResponse(r=>r.url().includes('/logs?')&&r.url().includes('limit=20')&&r.ok())
 await page.locator('footer select').selectOption('20')
 await resized
 await page.getByRole('button',{name:'取消统计',exact:true}).waitFor()
 assert.equal(countJobs().length,1,'page size change repeated the automatic count')
 assert.ok(!released.some(v=>v.id===firstCount.id),'pagination released active count')
 await page.getByRole('button',{name:'取消统计',exact:true}).click()
 await eventually(()=>released.some(v=>v.id===firstCount.id))
 await page.getByRole('button',{name:'统计总数',exact:true}).waitFor()
 assert.equal(countJobs().length,1,'cancellation automatically retriggered count')
 // Manual retry remains available after cancellation.
 await page.getByRole('button',{name:'统计总数',exact:true}).click()
 await eventually(()=>countJobs().length===2)
 await page.getByRole('button',{name:'取消统计',exact:true}).waitFor()
 await page.getByRole('button',{name:'取消统计',exact:true}).click()
 await eventually(()=>released.some(v=>v.id===countJobs()[1].id))
 await page.getByRole('button',{name:'统计总数',exact:true}).waitFor()
 // Complete the same async operation with a full-window summary, not a
 // page-local amount. Retry still uses the existing count waiter contract.
 await page.getByRole('button',{name:'统计总数',exact:true}).click()
 await eventually(()=>countJobs().length===3)
 Object.assign(countJobs()[2],{state:'success',phase:'done',result:{total:12345,consume_quota:'500000'}})
 const summary=page.getByTestId('log-query-summary')
 await summary.getByTestId('log-summary-total').getByText('12,345 条',{exact:true}).waitFor()
 await summary.getByTestId('log-summary-consume').getByText('¥6.90',{exact:true}).waitFor()
 assert.equal(await page.getByRole('button',{name:'统计总数',exact:true}).count(),0)
 assert.ok(await page.getByRole('button',{name:'列设置',exact:true}).isVisible())
 assert.ok(await page.getByRole('button',{name:'CSV 导出',exact:true}).isVisible())
 // Observe the actual browser fetch signal, not just ignored responses.
 await page.evaluate(()=>{
  const original=window.fetch.bind(window)
  const w=window
  w.__logRequests=[]
  window.fetch=(input,init)=>{
   const url=typeof input==='string'?input:input.url
   if(/\/queries\/[^/]+\/logs\?/.test(url)){
    const record={url,hasSignal:!!init?.signal,aborted:false}
    w.__logRequests.push(record)
    return new Promise((resolve,reject)=>{
     const signal=init?.signal
     const abort=()=>{record.aborted=true;reject(new DOMException('Aborted','AbortError'))}
     if(signal?.aborted)abort();else signal?.addEventListener('abort',abort,{once:true})
    })
   }
   return original(input,init)
  }
 })
 await page.getByRole('button',{name:'分类排行',exact:true}).click()
 await page.getByRole('button',{name:'日志查询',exact:true}).click()
 await page.waitForFunction(()=>window.__logRequests.length===1)
 await page.getByRole('button',{name:'分类排行',exact:true}).click()
 await page.waitForFunction(()=>window.__logRequests[0].hasSignal&&window.__logRequests[0].aborted)
 // Restore a real first page, then hold a subsequent page-size request.
 await page.reload()
 hold=false
 await page.getByRole('button',{name:'日志查询',exact:true}).click()
 await page.locator('footer select').waitFor()
 await page.evaluate(()=>{
  const original=window.fetch.bind(window)
  window.__pageRequests=[]
  window.fetch=(input,init)=>{
   const url=typeof input==='string'?input:input.url
   if(/\/queries\/[^/]+\/logs\?/.test(url)){
    const record={hasSignal:!!init?.signal,aborted:false};window.__pageRequests.push(record)
    return new Promise((resolve,reject)=>{
     const abort=()=>{record.aborted=true;reject(new DOMException('Aborted','AbortError'))}
     if(init?.signal?.aborted)abort();else init?.signal?.addEventListener('abort',abort,{once:true})
    })
   }
   return original(input,init)
  }
 })
 // A user can open a pinned old-row detail while the new snapshot is
 // pending. Its action must release only the background request.
 await page.getByRole('button',{name:'刷新',exact:true}).click()
 await page.waitForFunction(()=>window.__pageRequests.length===1)
 await page.getByRole('button',{name:'取消刷新',exact:true}).waitFor()
 const detailButton=page.getByTestId('analysis-results').getByRole('button',{name:'详情',exact:true}).first()
 await detailButton.click()
 await page.waitForFunction(()=>window.__pageRequests[0].hasSignal&&window.__pageRequests[0].aborted)
 await page.getByRole('dialog').waitFor()
 await page.keyboard.press('Escape')
 await page.getByRole('dialog').waitFor({state:'hidden'})
 await page.locator('footer select').selectOption('20')
 await page.waitForFunction(()=>window.__pageRequests.length===2)
 await page.getByRole('button',{name:'分类排行',exact:true}).click()
 await page.waitForFunction(()=>window.__pageRequests[1].hasSignal&&window.__pageRequests[1].aborted)
 // Use an exact binary size in the API fixture so the unit contract is
 // independent of the runner filesystem size and concurrent writes. The
 // settings page no longer has a storage panel; the size is shown in the
 // resource diagnostics on the independent Resource & I/O page.
 await page.route('**/api/analytics/v1/status',async route=>{
  const response=await route.fetch()
  if(!response.ok())return route.fulfill({response})
  const status=await response.json()
  status.storage={...status.storage,active_size_known:true,active_bytes:573*1024**2}
  await route.fulfill({response,json:status})
 })
 await page.getByRole('button',{name:'数据源与同步',exact:true}).click()
 await page.getByRole('button',{name:'资源与 I/O',exact:true}).click()
 await page.getByTestId('resources-page').waitFor()
 const field=page.getByTestId('resource-diagnostics').getByText('活跃快照大小',{exact:true}).locator('..')
 await field.getByText('573 MiB',{exact:true}).waitFor({timeout:20000})
 console.log('PASS switching pages, waiter release, shared layout newline and storage units')
}finally{await browser.close()}
