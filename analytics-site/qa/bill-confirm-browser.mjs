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
 const active={id:'bill-fixture',state:'pending',phase:'queued',scope:{user_id:2,user_name:'示例用户'}}
 const finished={id:'finished-fixture',state:'succeeded',preview_confirmed:true,scope:{token_id:3,token_name:'示例令牌',start_date:'2025-01-01',end_date:'2025-01-01'},artifacts:[{id:'excel',kind:'excel',name:'示例账单.xlsx',bytes:2048},{id:'zip',kind:'archive',name:'bill.zip',bytes:4096},{id:'group-summary',kind:'group-summary',name:'分组汇总.csv',bytes:1024}]}
 await page.route('**/api/analytics/v1/**',route=>route.fulfill({status:404,json:{error:'NOT_FOUND'}}))
 await page.route('**/api/analytics/v1/me',route=>route.fulfill({json:{role:'admin',mode:'demo'}}))
 await page.route('**/api/analytics/v1/status',route=>route.fulfill({json:{mode:'demo',redis_ok:true,snapshot:{snapshot_id:'snap-fixture',data_as_of:now}}}))
 await page.route('**/api/analytics/v1/bills',route=>{
  if(route.request().method()!=='POST')return route.fulfill({json:{items:[finished]}})
  created.push(route.request().postDataJSON())
  return route.fulfill({json:{job:active}})
 })
 await page.route('**/api/analytics/v1/bills/bill-fixture',route=>route.fulfill({json:active}))
 await page.route('**/api/analytics/v1/bills/preview',route=>route.fulfill({json:{id:'preview-fixture',state:'success'}}))
 const amounts={rows:2,consume:500000,refund:0,net:500000}
 const model={...amounts,name:'示例模型',group:'示例分组',prompt_tokens:1250000,completion_tokens:2300,cache_tokens:0,cache_creation_tokens:0}
 const group={...amounts,name:'示例分组',models:[model]}
 const token={...amounts,name:'示例令牌',user_id:2,token_id:3,groups:[group],models:[model]}
 await page.route('**/api/analytics/v1/query-jobs/preview-fixture',route=>route.fulfill({json:{id:'preview-fixture',state:'success',result:{snapshot_id:'snap-fixture',scope_hash:'scope-fixture',incomplete:false,...amounts,currency:{Rate:6.9,QuotaPerUnit:500000},groups:[group],tokens:[token]}}}))
 await page.goto(origin)
 await page.getByText('隔离数据环境',{exact:true}).waitFor()
 await page.locator('aside').getByRole('button',{name:'账单中心',exact:true}).click()
 const previewButton=page.getByRole('button',{name:'在线预览',exact:true})
 assert.ok(await previewButton.isDisabled())
 assert.equal(await page.getByRole('combobox',{name:'分组',exact:true}).count(),0)
 const scope=page.getByTestId('bill-scope-filters')
 const fields=[scope.getByTestId('date-range-trigger'),...['用户','令牌','渠道'].map(name=>scope.getByRole('combobox',{name,exact:true}))]
 const boxes=async()=>Promise.all(fields.map(field=>field.boundingBox()))
 const desktop=await boxes()
 assert.ok(desktop.every(Boolean))
 assert.ok(desktop.every(box=>Math.abs(box.y-desktop[0].y)<5),'桌面端四项应在同一行')
 assert.ok(desktop.slice(1).every((box,i)=>box.x>=desktop[i].x+desktop[i].width),'筛选项不可重叠')
 await page.setViewportSize({width:390,height:844})
 const mobile=await boxes()
 assert.ok(mobile.every(Boolean))
 assert.ok(mobile.slice(1).every((box,i)=>box.y>=mobile[i].y+mobile[i].height),'移动端应逐行排列')
 assert.ok(mobile.every(box=>box.x>=0&&box.x+box.width<=390),'移动端不得横向溢出')
 await page.setViewportSize({width:1440,height:1000})
 await page.getByTestId('date-range-trigger').click()
 await page.getByRole('dialog',{name:'选择日期范围'}).getByRole('button',{name:'取消',exact:true}).click()
 await page.route('**/api/analytics/v1/filter-options?*',route=>route.fulfill({json:{choices:[{value:'2',label:'示例用户 · ID 2'}],complete:true}}))
 await page.getByRole('combobox',{name:'用户',exact:true}).fill('示例用户')
 await page.getByRole('option',{name:'示例用户 · ID 2'}).click()
 await previewButton.click()
 const groupTab=page.getByRole('tab',{name:/按分组/})
 const tokenTab=page.getByRole('tab',{name:/按令牌/})
 await groupTab.waitFor()
 assert.equal(await groupTab.getAttribute('aria-selected'),'true')
 assert.equal(await page.getByRole('table',{name:'按分组账单汇总'}).getByText('示例模型').count(),0)
 await page.getByRole('button',{name:/示例分组/}).click()
 const groupTable=page.getByRole('table',{name:'按分组账单汇总'})
 await groupTable.getByText('1.25M',{exact:true}).waitFor()
 assert.match(await groupTable.innerText(),/6\.90/)
 await groupTab.focus()
 await groupTab.press('ArrowRight')
 assert.equal(await tokenTab.getAttribute('aria-selected'),'true')
 assert.equal(await groupTable.count(),0)
 const tokenTable=page.getByRole('table',{name:'按令牌账单汇总'})
 await tokenTable.getByRole('button',{name:/示例令牌/}).click()
 await tokenTable.getByText('示例模型',{exact:true}).waitFor()
 assert.ok(await tokenTable.getByText('示例分组',{exact:true}).count())
 await page.setViewportSize({width:390,height:844})
 const compact=page.getByTestId('bill-preview-mobile')
 await compact.waitFor()
 assert.equal(await tokenTable.count(),0)
 assert.ok(await compact.getByText('净消费（人民币）',{exact:true}).first().isVisible())
 await compact.getByText('示例模型',{exact:true}).waitFor()
 assert.ok(await compact.getByText('1.25M',{exact:true}).isVisible())
 const historyMobile=page.getByTestId('bill-history-mobile')
 await historyMobile.waitFor()
 assert.ok(await historyMobile.getByRole('button',{name:'查看 / 下载',exact:true}).isVisible())
 for(const width of [320,390,430]){
  await page.setViewportSize({width,height:844})
  const box=await compact.evaluate(el=>({scroll:el.scrollWidth,client:el.clientWidth,body:document.documentElement.scrollWidth,viewport:window.innerWidth}))
  assert.ok(box.scroll<=box.client+1&&box.body<=box.viewport+1,JSON.stringify(box))
 }
 await page.setViewportSize({width:390,height:844})
 if(artifactDir)await page.screenshot({path:path.join(artifactDir,'bill-preview-mobile.png')})
 await page.setViewportSize({width:1440,height:1000})
 await tokenTable.waitFor()
 await page.getByRole('checkbox',{name:'已核对账期、账单对象和金额，确认生成账单'}).check()
 await page.getByRole('button',{name:'确认并生成账单',exact:true}).click()
 await page.getByText('bill-fixture',{exact:true}).waitFor()
 if(artifactDir)await page.screenshot({path:path.join(artifactDir,'bill-confirm.png')})
 assert.equal(created.length,1)
 const [body]=created
 assert.equal(body.preview_confirmed,true,'缺少预览确认时后端返回 BILL_PREVIEW_CONFIRMATION_REQUIRED')
 assert.equal(body.confirm,true)
 assert.equal(body.user_id,2)
 assert.equal(Object.hasOwn(body,'group'),false)
 assert.ok(await page.getByText('用户 示例用户（ID 2）',{exact:true}).count())
 assert.equal(await page.getByRole('row').filter({hasText:'用户 示例用户（ID 2）'}).count(),0)
 assert.equal(await page.getByRole('button',{name:/查看/}).count(),1)
 assert.equal(await page.getByRole('link',{name:/下载/}).count(),0)
 await page.getByRole('button',{name:'查看 / 下载',exact:true}).click()
 const modal=page.getByRole('dialog',{name:'账单详情'})
 await modal.getByText('令牌 示例令牌（ID 3）',{exact:true}).waitFor()
 assert.equal(await modal.getByRole('link',{name:'下载 示例账单.xlsx'}).count(),1)
 assert.ok(await modal.getByRole('link',{name:'下载 bill.zip'}).isVisible())
 assert.equal(await modal.getByRole('link',{name:'下载 分组汇总.csv'}).count(),0)
 await modal.getByText('过程数据（CSV、清单等）',{exact:true}).click()
 assert.ok(await modal.getByRole('link',{name:'下载 分组汇总.csv'}).isVisible())
 await page.keyboard.press('Escape')
 await modal.waitFor({state:'hidden'})
 assert.equal(body.preview_job_id,'preview-fixture')
 assert.equal(body.scope_hash,'scope-fixture')
 assert.equal(body.snapshot_id,'snap-fixture')
 assert.deepEqual(errors,[])
})

test('嵌入模式账单中心支持在线预览与下载并隐藏写操作',async t=>{
 const page=await browser.newPage({viewport:{width:1280,height:900}})
 t.after(()=>page.close())
 const errors=[],capturedDownloads=[]
 page.on('pageerror',error=>errors.push(error.message))
 const now=Math.floor(Date.now()/1000)
 const finished={id:'finished-fixture',state:'succeeded',preview_confirmed:true,scope:{token_id:3,token_name:'示例令牌',start_date:'2025-01-01',end_date:'2025-01-01'},artifacts:[{id:'excel',kind:'excel',name:'示例账单.xlsx',bytes:2048}]}
 const amounts={rows:2,consume:500000,refund:0,net:500000}
 const model={...amounts,name:'示例模型',group:'示例分组',prompt_tokens:1250000,completion_tokens:2300,cache_tokens:0,cache_creation_tokens:0}
 const group={...amounts,name:'示例分组',models:[model]}
 const token={...amounts,name:'示例令牌',user_id:2,token_id:3,groups:[group],models:[model]}
 await page.route('**/api/analytics/v1/**',route=>route.fulfill({status:404,json:{error:'NOT_FOUND'}}))
 await page.route('**/api/analytics/v1/embed/session',route=>{
  const body=route.request().postDataJSON()
  assert.equal(body.page,'bills')
  assert.equal(body.frame,'frame-fixture')
  assert.equal(body.skey,'ticket-fixture')
  return route.fulfill({json:{role:'embed-readonly',page:'bills',session:'session-fixture'}})
 })
 await page.route('**/api/analytics/v1/me',route=>{
  assert.equal(route.request().headers()['x-analytics-embed-session'],'session-fixture')
  return route.fulfill({json:{role:'embed-readonly',mode:'mirror'}})
 })
 await page.route('**/api/analytics/v1/status',route=>route.fulfill({json:{mode:'mirror',redis_ok:true,snapshot:{snapshot_id:'snap-fixture',data_as_of:now}}}))
 await page.route('**/api/analytics/v1/bills',route=>{
  assert.equal(route.request().method(),'GET')
  return route.fulfill({json:[finished]})
 })
 await page.route('**/api/analytics/v1/filter-options?*',route=>route.fulfill({json:{choices:[{value:'2',label:'示例用户 · ID 2'}],complete:true}}))
 await page.route('**/api/analytics/v1/bills/preview',route=>route.fulfill({status:202,json:{id:'preview-fixture',state:'success'}}))
 await page.route('**/api/analytics/v1/query-jobs/preview-fixture',route=>route.fulfill({json:{id:'preview-fixture',state:'success',result:{snapshot_id:'snap-fixture',scope_hash:'scope-fixture',incomplete:false,...amounts,currency:{Rate:6.9,QuotaPerUnit:500000},groups:[group],tokens:[token]}}}))
 await page.route('**/api/analytics/v1/bills/finished-fixture/artifacts/excel',route=>{
  const h=route.request().headers()
  capturedDownloads.push({embed:h['x-analytics-embed'],frame:h['x-analytics-embed-frame'],session:h['x-analytics-embed-session'],cookie:h.cookie})
  return route.fulfill({status:200,headers:{'Content-Type':'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet','Content-Disposition':'attachment; filename="示例账单.xlsx"'},body:'xlsx-fixture'})
 })
 await page.goto(origin+'/?embed=1&page=bills&frame=frame-fixture#skey=ticket-fixture')
 await page.getByRole('heading',{name:'账单中心',exact:true}).waitFor()
 assert.equal(await page.locator('aside').count(),0)
 await page.getByRole('combobox',{name:'用户',exact:true}).fill('示例用户')
 await page.getByRole('option',{name:'示例用户 · ID 2'}).click()
 await page.getByRole('button',{name:'在线预览',exact:true}).click()
 await page.getByRole('tab',{name:/按分组/}).waitFor()
 assert.equal(await page.getByRole('button',{name:'确认并生成账单',exact:true}).count(),0)
 await page.getByText(/嵌入模式仅支持在线预览与结果核对/).waitFor()
 await page.getByRole('button',{name:'查看 / 下载',exact:true}).click()
 const modal=page.getByRole('dialog',{name:'账单详情'})
 assert.equal(await modal.getByRole('button',{name:'作废账单',exact:true}).count(),0)
 assert.equal(await modal.getByRole('button',{name:'删除账单',exact:true}).count(),0)
 await modal.getByRole('button',{name:'下载 示例账单.xlsx',exact:true}).click()
 await page.getByText('已开始下载 示例账单.xlsx').waitFor()
 assert.deepEqual(capturedDownloads,[{embed:'1',frame:'frame-fixture',session:'session-fixture',cookie:undefined}])
 assert.deepEqual(errors,[])
})
