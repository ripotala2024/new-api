import assert from 'node:assert/strict'
import {mkdir} from 'node:fs/promises'
import {createRequire} from 'node:module'
import path from 'node:path'
import {after,before,test} from 'node:test'

const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const origin=process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004'
const artifactDir=process.env.ANALYTICS_UI_ARTIFACT_DIR
let browser
before(async()=>{
 if(artifactDir)await mkdir(artifactDir,{recursive:true})
 browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
})
after(async()=>{await browser?.close()})

async function setup(t){
 const page=await browser.newPage({viewport:{width:1440,height:1000}})
 t.after(()=>page.close())
 const errors=[],native=[]
 page.on('pageerror',e=>errors.push(e.message))
 page.on('dialog',d=>{native.push(d.type());void d.dismiss()})
 const now=Math.floor(Date.now()/1000)
 const snapshot={snapshot_id:'snap-fixture',data_as_of:now,coverage_start:now-86400,generated_at:now,files:3}
 await page.route('**/api/analytics/v1/**',r=>r.fulfill({status:404,json:{error:'NOT_FOUND'}}))
 await page.route('**/api/analytics/v1/me',r=>r.fulfill({json:{role:'admin',mode:'mirror'}}))
 await page.route('**/api/analytics/v1/status',r=>r.fulfill({json:{mode:'mirror',redis_ok:true,snapshot,sync:{paused:true,running:false}}}))
 return {page,errors,native,snapshot,now}
}
async function open(page,name){
 await page.goto(origin)
 await page.locator('aside').getByRole('button',{name,exact:true}).click()
}
const dialog=(page,title)=>page.getByRole('alertdialog',{name:title,exact:true})

test('GC 使用站内确认，取消、Esc、关闭均不提交；重复点击只提交原计划一次',async t=>{
 const {page,errors,native,snapshot}=await setup(t)
 const posted=[]
 const plan={current:snapshot.snapshot_id,plan_sha256:'a'.repeat(64),expired_manifests:1619,unreferenced_parquet:12766,total_bytes:11000000000,reclaimable_bytes:10800000000}
 const state={state:'success',action:'preview',plan}
 await page.route('**/api/analytics/v1/snapshots',r=>r.fulfill({json:[snapshot]}))
 await page.route('**/api/analytics/v1/admin/storage/gc',r=>{
  if(r.request().method()==='POST'){posted.push(r.request().postDataJSON());return r.fulfill({json:{state:'queued',action:'apply',plan}})}
  return r.fulfill({json:{config:{mode:'manual',batch:512,interval_seconds:600,warn_percent:75,urgent_percent:85},status:state,capacity_known:true,capacity_bytes:20000000000,free_bytes:8000000000,used_percent:60,keep_versions:8,grace_seconds:1800}})
 })
 await open(page,'快照管理')
 const trigger=page.getByRole('button',{name:'安全回收一批',exact:true})
 const confirm=dialog(page,'确认安全回收')
 for(const close of ['cancel','escape','close']){
  await trigger.click()
  await confirm.waitFor()
  assert.ok(await confirm.getByText('待回收 Parquet',{exact:true}).isVisible())
  assert.equal(await confirm.getByRole('button',{name:'取消',exact:true}).evaluate(el=>document.activeElement===el),true)
  if(close==='cancel')await confirm.getByRole('button',{name:'取消',exact:true}).click()
  else if(close==='escape')await page.keyboard.press('Escape')
  else await confirm.getByRole('button',{name:'关闭确认弹窗'}).click()
  await confirm.waitFor({state:'hidden'})
  assert.equal(posted.length,0)
  assert.equal(await trigger.evaluate(el=>document.activeElement===el),true)
 }
 await trigger.click()
 await confirm.waitFor()
 if(artifactDir)await page.screenshot({path:path.join(artifactDir,'snapshot-gc-confirm.png')})
 // Two synchronous clicks on the same DOM node must not resolve twice.
 const request=page.waitForRequest(r=>r.method()==='POST'&&new URL(r.url()).pathname.endsWith('/admin/storage/gc'))
 await confirm.getByRole('button',{name:'确认回收',exact:true}).evaluate(el=>{el.click();el.click()})
 await request
 await confirm.waitFor({state:'hidden'})
 await page.getByText('已提交安全回收任务',{exact:true}).waitFor()
 assert.deepEqual(posted,[{action:'apply',current:plan.current,plan_sha256:plan.plan_sha256}])
 assert.deepEqual(native,[])
 assert.deepEqual(errors,[])
})

test('账单详情中的二次确认：Escape 只关闭顶层，保留父弹窗及其滚动保护',async t=>{
 const {page,errors,native}=await setup(t)
 const posted=[]
 const bill={id:'finished-fixture',state:'succeeded',preview_confirmed:true,scope:{token_id:3,token_name:'示例令牌',start_date:'2026-12-01',end_date:'2026-12-01'},artifacts:[{id:'excel',kind:'excel',name:'示例账单.xlsx',bytes:2048}]}
 let items=[bill]
 await page.route('**/api/analytics/v1/bills',r=>r.fulfill({json:{items}}))
 await page.route('**/api/analytics/v1/bills/finished-fixture',r=>{
  if(r.request().method()==='DELETE'){posted.push('delete');items=[];return r.fulfill({json:{ok:true}})}
  return r.fulfill({json:bill})
 })
 await page.route('**/api/analytics/v1/bills/finished-fixture/void',r=>{posted.push('void');return r.fulfill({json:{...bill,state:'voided'}})})
 await open(page,'账单中心')
 await page.getByRole('button',{name:'查看 / 下载',exact:true}).click()
 const detail=page.getByRole('dialog',{name:'账单详情'})
 const voidTrigger=detail.getByRole('button',{name:'作废账单',exact:true})
 await voidTrigger.click()
 const confirm=dialog(page,'确认作废账单')
 await confirm.waitFor()
 assert.equal(await page.evaluate(()=>document.body.style.overflow),'hidden')
 await page.keyboard.press('Escape')
 await confirm.waitFor({state:'hidden'})
 await detail.waitFor()
 assert.equal(await voidTrigger.evaluate(el=>document.activeElement===el),true)
 assert.equal(await page.evaluate(()=>document.body.style.overflow),'hidden')
 assert.deepEqual(posted,[])
 await detail.getByRole('button',{name:'删除账单',exact:true}).click()
 const deletion=dialog(page,'确认删除账单')
 await deletion.waitFor()
 if(artifactDir)await page.screenshot({path:path.join(artifactDir,'bill-nested-confirm.png')})
 const request=page.waitForRequest(r=>r.method()==='DELETE'&&new URL(r.url()).pathname.endsWith('/bills/finished-fixture'))
 await deletion.getByRole('button',{name:'删除账单',exact:true}).click()
 await request
 await detail.waitFor({state:'hidden'})
 await page.getByText('账单已删除',{exact:true}).waitFor()
 assert.notEqual(await page.evaluate(()=>document.body.style.overflow),'hidden')
 assert.deepEqual(posted,['delete'])
 assert.deepEqual(native,[])
 assert.deepEqual(errors,[])
})

test('快照回退和共享任务停止使用明确的站内确认，取消不执行',async t=>{
 const {page,native,errors,snapshot,now}=await setup(t)
 const writes=[]
 const older={...snapshot,snapshot_id:'older-fixture',generated_at:now-120}
 await page.route('**/api/analytics/v1/admin/storage/gc',r=>r.fulfill({json:{config:{mode:'preview'},status:{state:'idle'}}}))
 await page.route('**/api/analytics/v1/snapshots',r=>r.fulfill({json:[snapshot,older]}))
 await page.route('**/api/analytics/v1/admin/rollback',r=>{writes.push(r.request().postDataJSON());return r.fulfill({json:snapshot})})
 await page.route('**/api/analytics/v1/preaggregates',r=>r.fulfill({json:{snapshot,coverage:{missing_days:[]},jobs:[{id:'task-fixture',operation:'statistics',state:'running',phase:'waiting',started:now,waiters:2}]}}))
 await page.route('**/api/analytics/v1/query-jobs/task-fixture/cancel',r=>{writes.push(r.request().postDataJSON());return r.fulfill({json:{ok:true}})})
 await open(page,'快照管理')
 await page.getByRole('row').filter({hasText:'older-fixture'}).getByRole('button',{name:'回退',exact:true}).click()
 await dialog(page,'确认回退快照').getByRole('button',{name:'取消',exact:true}).click()
 await dialog(page,'确认回退快照').waitFor({state:'hidden'})
 await page.locator('aside').getByRole('button',{name:'预聚合与缓存',exact:true}).click()
 await page.getByRole('button',{name:'停止任务',exact:true}).click()
 const stop=dialog(page,'确认停止后台任务')
 await stop.getByText('该操作会影响所有共享等待者。',{exact:false}).waitFor()
 await stop.getByRole('button',{name:'取消',exact:true}).click()
 await stop.waitFor({state:'hidden'})
 assert.deepEqual(writes,[])
 assert.deepEqual(native,[])
 assert.deepEqual(errors,[])
})

test('批量 GC 一次授权、展示累计进度并按任务 ID 停止',async t=>{
 const {page,errors,native,snapshot}=await setup(t)
 const posted=[]
 const plan={current:snapshot.snapshot_id,plan_sha256:'a'.repeat(64),expired_manifests:200,unreferenced_parquet:800,reclaimable_bytes:10800000000}
 let state={state:'success',action:'preview',plan}
 let mode='manual'
 const bulk={phase:'sweeping',total_manifests:200,total_parquet:800,removed_manifests:200,removed_parquet:312,removed_dirs:0,batches:1,remaining:488}
 await page.route('**/api/analytics/v1/snapshots',r=>r.fulfill({json:[snapshot]}))
 await page.route('**/api/analytics/v1/admin/storage/gc',r=>{
  if(r.request().method()==='POST'){
   const body=r.request().postDataJSON();posted.push(body)
   if(body.action==='bulk')state={state:'running',action:'bulk',job_id:'gc-bulk-1',plan,bulk}
   if(body.action==='cancel')state={state:'canceled',action:'bulk',job_id:'gc-bulk-1',bulk:{...bulk,phase:'canceled'}}
   return r.fulfill({json:state})
  }
  return r.fulfill({json:{config:{mode,batch:512,interval_seconds:600},status:state,capacity_known:true,capacity_bytes:20000000000,free_bytes:8000000000,used_percent:60}})
 })
 await open(page,'快照管理')
 const trigger=page.getByRole('button',{name:'批量安全回收',exact:true})
 await trigger.click()
 const confirm=dialog(page,'确认批量安全回收')
 await confirm.getByRole('button',{name:'取消',exact:true}).click()
 await confirm.waitFor({state:'hidden'})
 assert.deepEqual(posted,[])
 await trigger.click()
 await confirm.getByRole('button',{name:'开始批量回收',exact:true}).click()
 const progress=page.getByTestId('snapshot-gc-bulk')
 await progress.getByRole('progressbar',{name:'批量回收进度'}).waitFor()
 assert.equal(await progress.getByRole('progressbar').getAttribute('aria-valuenow'),'51')
 assert.ok(await trigger.isDisabled())
 if(artifactDir)await page.screenshot({path:path.join(artifactDir,'snapshot-gc-bulk.png')})
 // Return to the page: the job is server-side, not tied to a browser click loop.
 await page.reload()
 await page.locator('aside').getByRole('button',{name:'快照管理',exact:true}).click()
 await page.getByRole('button',{name:'停止批量回收',exact:true}).click()
 await progress.getByText(/本次未回收项可能/).waitFor()
 assert.deepEqual(posted,[{action:'bulk',current:plan.current,plan_sha256:plan.plan_sha256},{action:'cancel',job_id:'gc-bulk-1'}])
 assert.equal(await page.getByRole('button',{name:'停止批量回收',exact:true}).count(),0)
 assert.ok(await trigger.isDisabled())
 assert.deepEqual(native,[])
 assert.deepEqual(errors,[])
})
