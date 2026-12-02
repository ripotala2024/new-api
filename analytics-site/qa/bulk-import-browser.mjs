// Browser regression using only the CI isolated PG/Redis fixture.
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'
import {mkdir} from 'node:fs/promises'
import path from 'node:path'

const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
const dir=process.env.ANALYTICS_UI_ARTIFACT_DIR
await mkdir(dir,{recursive:true})
const page=await browser.newPage({viewport:{width:1440,height:1000}})
const errors=[]
page.on('pageerror',e=>errors.push(e.message))
try{
 await page.goto(process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004')
 await page.getByLabel('管理员密码').fill(process.env.ANALYTICS_ADMIN_PASSWORD)
 await page.getByRole('button',{name:'登录分析中心'}).click()
 await page.getByRole('button',{name:'数据源与同步',exact:true}).click()
 const bulk=page.getByTestId('bulk-import-panel')
 const tabs=page.getByRole('tablist',{name:'数据源与同步'})
 await tabs.getByRole('tab',{name:'同步概况',selected:true}).waitFor()
 await bulk.waitFor({state:'hidden'})
 if(await tabs.getByRole('tab',{name:'资源与 I/O',exact:true}).count())throw Error('resources must be an independent page')
 await page.getByRole('button',{name:'资源与 I/O',exact:true}).click()
 await page.getByTestId('resources-page').waitFor()
 const diagnostics=page.getByTestId('resource-diagnostics')
 await diagnostics.getByTestId('duckdb-diagnostics').getByText('DuckDB · 分析引擎',{exact:true}).waitFor()
 await diagnostics.getByTestId('redis-diagnostics').getByText('Redis · 独立缓存服务',{exact:true}).waitFor()
 await diagnostics.getByText('应用缓存命中率',{exact:true}).waitFor()
 await diagnostics.scrollIntoViewIfNeeded()
 await diagnostics.screenshot({path:path.join(dir,'resource-diagnostics-desktop.png')})
 await page.getByRole('button',{name:'数据源与同步',exact:true}).click()
 const importTab=tabs.getByRole('tab',{name:'历史导入',exact:true})
 await importTab.click()
 const start=bulk.getByRole('button',{name:'开始批量导入'})
 assert.ok(await start.isDisabled())
 await page.getByRole('button',{name:'暂停同步',exact:true}).click()
 const shanghai=new Date(Date.now()+8*3600000)
 const day=(offset)=>new Date(shanghai.getTime()+offset*86400000).toISOString().slice(0,10)
 await bulk.getByTestId('date-range-trigger').click()
 const dates=page.getByRole('dialog',{name:'选择日期范围'})
 await dates.getByLabel('开始日期',{exact:true}).fill(day(-1))
 await dates.getByLabel('结束日期',{exact:true}).fill(day(1))
 await dates.getByRole('button',{name:'确定',exact:true}).click()
 await bulk.getByLabel('每批最大行数',{exact:true}).fill('10001')
 assert.ok(await start.isDisabled())
 await bulk.getByLabel('每批最大行数',{exact:true}).fill('2')
 await importTab.focus()
 await importTab.press('ArrowRight')
 await tabs.getByRole('tab',{name:'数据源与水位',selected:true}).waitFor()
 await importTab.click()
 assert.equal(await bulk.getByLabel('每批最大行数',{exact:true}).inputValue(),'2')
 await bulk.getByLabel('DuckDB 内存（MB）',{exact:true}).fill('99999')
 assert.ok(await start.isDisabled())
 await bulk.getByLabel('DuckDB 内存（MB）',{exact:true}).fill('384')
 await bulk.getByLabel('临时磁盘（MB）',{exact:true}).fill('512')
 await start.click({timeout:90000})
 const confirmation=page.getByRole('dialog',{name:'确认历史批量导入'})
 assert.ok(await confirmation.getByRole('button',{name:'确认并启动'}).isDisabled())
 await confirmation.getByRole('checkbox').check()
 await confirmation.getByRole('button',{name:'确认并启动'}).click()
 await bulk.getByTestId('bulk-import-progress').waitFor()
 await page.reload()
 await page.getByRole('button',{name:'数据源与同步',exact:true}).click()
 await importTab.click()
 await page.getByTestId('bulk-job-state').getByText('已完成',{exact:true}).waitFor({timeout:90000})
 const progress=page.getByTestId('bulk-import-progress')
 assert.match(await progress.innerText(),/4 \/ 4/)
 assert.match(await progress.getByTestId('bulk-job-rows').innerText(),/7\s*行/)
 const status=await page.evaluate(async()=>await (await fetch('/api/analytics/v1/status')).json())
 assert.equal(status.sync.bulk_import.rows,7)
 assert.equal(status.sync.bulk_import.pages,5)
 assert.equal(status.sync.bulk_import.completed_kinds,4)
 assert.equal(status.sync.bulk_import.budget.memory_mb,384)
 assert.equal(status.sync.bulk_import.budget.spill_mb,512)
 assert.equal(status.duckdb.memory_limit_mb,400)
 assert.equal(status.duckdb.spill_limit_mb,256)
 assert.ok(!status.sync.bulk_checkpoint)
 assert.equal(status.sync.paused,true)
 assert.equal(status.sync.running,false)
 await bulk.scrollIntoViewIfNeeded()
 await bulk.screenshot({path:path.join(dir,'bulk-import-desktop.png')})
 await page.setViewportSize({width:390,height:844})
 await bulk.scrollIntoViewIfNeeded()
 await bulk.screenshot({path:path.join(dir,'bulk-import-mobile.png')})
 await page.setViewportSize({width:1440,height:1000})
 // Reproduce the original failure independently of import speed: a full
 // diagnostic response takes longer than the old 2s interval, while
 // committed batch status continues to advance on the lightweight route.
 const slowStatus='**/api/analytics/v1/status'
 const liveStatus='**/api/analytics/v1/admin/sync/status'
 let livePolls=0,fullInFlight=0,maxFullInFlight=0,advanced=false
 let markFullStarted
 const firstFullStarted=new Promise(resolve=>{markFullStarted=resolve})
 await page.route(slowStatus,async route=>{
  fullInFlight++;maxFullInFlight=Math.max(maxFullInFlight,fullInFlight);markFullStarted()
  try{await new Promise(resolve=>setTimeout(resolve,3500));const response=await route.fetch();await route.fulfill({response})}
  finally{fullInFlight--}
 })
 await page.route(liveStatus,async route=>{
  livePolls++
  const observed=Math.floor(Date.now()/1000)
  advanced=advanced||livePolls>=2&&fullInFlight>0
  const rows=advanced?2036765:1499508,pages=advanced?1174:1000
  const original=status.sync.bulk_import
  await route.fulfill({json:{...status.sync,running:true,paused:true,rows,observed_at:observed,
   bulk_import:{...original,id:'bulk-live-regression',state:'running',started:observed-120,finished:0,phase:'scan',kind:'common',completed_kinds:0,kind_rows:[rows,0,0,0],rows,pages,last_page_at:observed,rows_per_second:500}}})
 })
 await Promise.race([firstFullStarted,new Promise((_,reject)=>setTimeout(()=>reject(new Error('full status poll did not start')),20000))])
 await page.getByTestId('bulk-job-rows').getByText('2,036,765',{exact:false}).waitFor({timeout:30000})
 const liveProgress=page.getByTestId('bulk-import-progress')
 assert.match(await liveProgress.innerText(),/1,174\s*批/)
 assert.match(await liveProgress.innerText(),/500\s*行\/秒/)
 assert.ok(livePolls>=2)
 assert.ok(maxFullInFlight<=1,'periodic full status requests must not overlap')
 await page.unrouteAll({behavior:'wait'})
 await page.getByTestId('bulk-job-state').getByText('已完成',{exact:true}).waitFor({timeout:30000})
 await page.getByRole('button',{name:'恢复同步',exact:true}).click()
 assert.deepEqual(errors,[])
 console.log('PASS Portal bulk import pause gate, parameter validation, confirmation, service job survives refresh, seven source rows, all four kinds and manual resume')
}finally{await page.unrouteAll({behavior:'ignoreErrors'});await browser.close()}
