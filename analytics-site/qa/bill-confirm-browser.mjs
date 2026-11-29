import assert from 'node:assert/strict'
import {mkdir} from 'node:fs/promises'
import {createRequire} from 'node:module'
import path from 'node:path'
import {after, before, test} from 'node:test'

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

// 使用真实的 Portal 构建，只替换会话、快照、预览任务和账单接口的 HTTP 响应。
// 其余接口统一返回 404：夹具会话在真实服务上没有 Cookie，未拦截的查询会得到
// 401 并让 Portal 退回登录页。Playwright 按注册的逆序匹配，兜底路由须最先注册。
test('确认生成账单时提交预览确认',async t=>{
 const page=await browser.newPage({viewport:{width:1440,height:1000}})
 t.after(()=>page.close())
 const errors=[],created=[]
 page.on('pageerror',error=>errors.push(error.message))
 const now=Math.floor(Date.now()/1000)
 await page.route('**/api/analytics/v1/**',route=>route.fulfill({status:404,json:{error:'NOT_FOUND'}}))
 await page.route('**/api/analytics/v1/me',route=>route.fulfill({json:{role:'admin',mode:'demo'}}))
 await page.route('**/api/analytics/v1/status',route=>route.fulfill({json:{mode:'demo',redis_ok:true,snapshot:{snapshot_id:'snap-fixture',data_as_of:now}}}))
 await page.route('**/api/analytics/v1/bills',route=>{
  if(route.request().method()!=='POST')return route.fulfill({json:{items:[]}})
  created.push(route.request().postDataJSON())
  return route.fulfill({json:{job:{id:'bill-fixture',state:'pending',phase:'queued'}}})
 })
 await page.route('**/api/analytics/v1/bills/bill-fixture',route=>route.fulfill({json:{id:'bill-fixture',state:'pending',phase:'queued'}}))
 await page.route('**/api/analytics/v1/bills/preview',route=>route.fulfill({json:{id:'preview-fixture',state:'success'}}))
 await page.route('**/api/analytics/v1/query-jobs/preview-fixture',route=>route.fulfill({json:{id:'preview-fixture',state:'success',result:{snapshot_id:'snap-fixture',scope_hash:'scope-fixture',incomplete:false,rows:2,consume:30,refund:0,net:30,groups:[],tokens:[]}}}))
 await page.goto(origin)
 await page.getByText('隔离数据环境',{exact:true}).waitFor()
 await page.locator('aside').getByRole('button',{name:'账单中心',exact:true}).click()
 await page.getByRole('button',{name:'在线预览',exact:true}).click()
 await page.getByRole('checkbox',{name:'已核对账期、客户和金额，确认生成账单'}).check()
 await page.getByRole('button',{name:'确认并生成账单',exact:true}).click()
 await page.getByText('bill-fixture',{exact:true}).waitFor()
 if(artifactDir)await page.screenshot({path:path.join(artifactDir,'bill-confirm.png')})
 assert.equal(created.length,1)
 const [body]=created
 assert.equal(body.preview_confirmed,true,'缺少预览确认时后端返回 BILL_PREVIEW_CONFIRMATION_REQUIRED')
 assert.equal(body.confirm,true)
 assert.equal(body.preview_job_id,'preview-fixture')
 assert.equal(body.scope_hash,'scope-fixture')
 assert.equal(body.snapshot_id,'snap-fixture')
 assert.deepEqual(errors,[])
})
