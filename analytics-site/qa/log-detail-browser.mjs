// Browser regression for the isolated CI fixture only. No production access.
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'
import {mkdir} from 'node:fs/promises'
import path from 'node:path'

const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
const dir=process.env.ANALYTICS_UI_ARTIFACT_DIR
await mkdir(dir,{recursive:true})
const page=await browser.newPage({viewport:{width:1440,height:1000},permissions:['clipboard-read','clipboard-write']})
const errors=[]
page.on('pageerror',e=>errors.push(e.message))
const dialog=page.getByRole('dialog')
const inspector=dialog.getByTestId('request-inspector')
const textIn=(root,value)=>root.getByText(value,{exact:false}).first()
async function openRow(row){
 await row.getByRole('button',{name:'详情',exact:true}).click()
 await inspector.waitFor({state:'visible',timeout:45000})
}
async function close(){
 await page.keyboard.press('Escape')
 await dialog.waitFor({state:'hidden'})
}
async function category(name){
 await page.getByRole('button',{name,exact:true}).click()
 await page.getByRole('row').filter({has:page.getByRole('button',{name:'详情',exact:true})}).first().waitFor({state:'visible',timeout:45000})
}
try{
 await page.goto(process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004')
 await page.getByLabel('管理员密码').fill(process.env.ANALYTICS_ADMIN_PASSWORD)
 await page.getByRole('button',{name:'登录分析中心'}).click()
 // Wait for automatic overview to finish before switching pages.
 await page.getByText('消耗金额（人民币）',{exact:true}).first().waitFor({state:'visible',timeout:45000})
 await page.getByRole('button',{name:'日志查询',exact:true}).click()
 const consume=page.getByRole('row').filter({hasText:'alice'}).filter({hasText:'消费'}).first()
 await consume.waitFor({state:'visible',timeout:45000})
 const upstreamHeader=page.getByTestId('log-table').locator('th[data-column="upstream_request_id"]')
 await upstreamHeader.waitFor({state:'attached'})
 assert.equal(await upstreamHeader.innerText(),'上游 Request ID')
 // Real fixture rows: channel ID is compact, full channel name is hover/focus
 // tooltip, identifiers copy without opening the details dialog.
 const channel=consume.getByTestId('log-copy-channel_id')
 assert.equal(await channel.innerText(),'2')
 await channel.hover()
 const tooltip=page.getByRole('tooltip')
 await tooltip.getByText('渠道 #2 · Fixture B',{exact:true}).waitFor()
 assert.equal(await consume.getByText('Fixture B',{exact:true}).count(),0)
 await channel.click()
 await page.waitForFunction(async()=>await navigator.clipboard.readText()==='2')
 assert.equal(await dialog.count(),0)
 for(const [field,value] of [['group_name','default'],['model_name','demo-model'],['token_name','demo-token'],['upstream_request_id','up-2']]){
  const button=consume.getByTestId('log-copy-'+field)
  await button.click()
  await page.waitForFunction(async expected=>await navigator.clipboard.readText()===expected,value)
  assert.equal(await dialog.count(),0)
 }
 assert.equal(await consume.getByTestId('log-performance').count(),1)
 // The HTTP fallback must also copy the complete string.
 await page.evaluate(()=>{Object.defineProperty(navigator,'clipboard',{configurable:true,value:undefined})})
 await consume.getByTestId('log-copy-model_name').click()
 await page.evaluate(()=>{delete navigator.clipboard})
 await page.waitForFunction(async()=>await navigator.clipboard.readText()==='demo-model')
 assert.equal(await dialog.count(),0)
 await page.getByTestId('log-table-scroll').evaluate(el=>{el.scrollLeft=0})
 await page.screenshot({path:path.join(dir,'log-list-desktop.png')})
 await page.setViewportSize({width:390,height:844})
 const mobileList=page.getByTestId('log-mobile-list')
 await mobileList.waitFor()
 const mobileRow=mobileList.getByTestId('log-mobile-row').filter({hasText:'alice'}).filter({hasText:'消费'}).first()
 assert.equal(await page.getByTestId('log-table').count(),0)
 for(const field of ['model_name','quota','channel_id','username','created_at','token_name'])assert.ok(await mobileRow.getByTestId('log-copy-'+field).isVisible(),field)
 await mobileRow.getByText('更多字段',{exact:true}).click()
 assert.ok(await mobileRow.getByTestId('log-copy-upstream_request_id').isVisible())
 await mobileRow.getByTestId('log-copy-model_name').click()
 await page.waitForFunction(async()=>await navigator.clipboard.readText()==='demo-model')
 for(const width of [320,390,430]){
  await page.setViewportSize({width,height:844})
  const bounds=await mobileRow.evaluate(el=>({row:el.scrollWidth,client:el.clientWidth,body:document.documentElement.scrollWidth,viewport:window.innerWidth}))
  assert.ok(bounds.row<=bounds.client+1&&bounds.body<=bounds.viewport+1,JSON.stringify(bounds))
 }
 await page.setViewportSize({width:390,height:844})
 await page.screenshot({path:path.join(dir,'log-list-mobile.png')})
 await mobileRow.getByRole('button',{name:'详情'}).click()
 await inspector.waitFor({state:'visible',timeout:45000})
 await close()
 await page.setViewportSize({width:1440,height:1000})
 await page.getByTestId('log-table').waitFor()
 await consume.getByTestId('log-row-whitespace').click()
 await inspector.waitFor({state:'visible',timeout:45000})
 await close()
 // Focus the semantic table row rather than a copy button; Enter opens details.
 await consume.focus()
 await consume.press('Enter')
 await inspector.waitFor({state:'visible',timeout:45000})
 await close()
 await openRow(consume)
 await inspector.getByText('up-2',{exact:true}).waitFor()
 await inspector.getByText('claude-cli/2.1.266 (external, cli)',{exact:true}).waitFor()
 await inspector.getByText('0.112.1',{exact:true}).waitFor()
 await inspector.getByRole('heading',{name:'请求协议转换',exact:true}).waitFor()
 await inspector.getByRole('heading',{name:'用量回查与结算',exact:true}).waitFor()
 assert.doesNotMatch(await inspector.innerText(),/never-export-this-secret/)
 const cny=new Intl.NumberFormat('zh-CN',{style:'currency',currency:'CNY',minimumFractionDigits:2,maximumFractionDigits:6})
 assert.equal(await inspector.getByTestId('recorded-cost').innerText(),cny.format(10/500000*6.9))
 const formula=await inspector.getByTestId('billing-formula').innerText()
 assert.ok(formula.includes(cny.format(728/500000*6.9)),formula)
 assert.match(formula,/728/)
 assert.match(await inspector.innerText(),/记录额度与基础公式重算不同/)
 for(const heading of ['费用计算明细','Token 用量','请求信息','请求性能','模型与渠道']){
  await inspector.getByRole('heading',{name:heading,exact:true}).waitFor()
 }
 assert.equal(await inspector.getByText('登录方式',{exact:true}).count(),0)
 const details=inspector.locator('details')
 assert.equal(await details.count(),2)
 assert.equal(await details.first().evaluate(el=>el.open),false)
 await details.first().locator('summary').click()
 assert.equal(await details.first().evaluate(el=>el.open),true)
 await details.first().locator('summary').click()
 await page.screenshot({path:path.join(dir,'consume-desktop.png')})
 // Resize the open modal. The page must not horizontally overflow and the
 // close button must stay reachable after scrolling the detail body.
 await page.setViewportSize({width:390,height:844})
 const mobile=await dialog.evaluate(el=>({
  dialogWidth:el.getBoundingClientRect().width,
  viewport:window.innerWidth,
  bodyWidth:document.documentElement.scrollWidth,
  scrollable:el.querySelector('.overflow-auto')?.scrollHeight>el.querySelector('.overflow-auto')?.clientHeight
 }))
 assert.ok(mobile.dialogWidth<=mobile.viewport && mobile.bodyWidth<=mobile.viewport+1,JSON.stringify(mobile))
 assert.ok(mobile.scrollable,JSON.stringify(mobile))
 await page.screenshot({path:path.join(dir,'consume-mobile.png')})
 await dialog.evaluate(el=>{const body=el.querySelector('.overflow-auto');if(body)body.scrollTop=body.scrollHeight})
 const closeBox=await dialog.getByRole('button',{name:'关闭',exact:true}).boundingBox()
 assert.ok(closeBox&&closeBox.y>=0&&closeBox.y+closeBox.height<=844)
 await dialog.getByRole('button',{name:'关闭',exact:true}).click()
 await dialog.waitFor({state:'hidden'})
 await page.setViewportSize({width:1440,height:1000})
 // Common error and non-consumption must not render billing formula.
 await openRow(page.getByRole('row').filter({hasText:'alice'}).filter({hasText:'错误'}).first())
 assert.match(await inspector.innerText(),/HTTP 429/)
 await inspector.getByText('fixture-rejection/1.0',{exact:true}).waitFor()
 await inspector.getByText('up-1',{exact:true}).waitFor()
 assert.equal(await inspector.getByTestId('billing-formula').count(),0)
 await page.screenshot({path:path.join(dir,'error-desktop.png')})
 await close()
 await category('登录日志')
 await openRow(page.getByRole('row').filter({has:page.getByRole('button',{name:'详情',exact:true})}).first())
 assert.equal(await inspector.getAttribute('data-category'),'login')
 await textIn(inspector,'登录与安全审计').waitFor()
 await inspector.getByText('Mozilla/5.0 FixtureBrowser/1.0',{exact:true}).waitFor()
 assert.equal(await inspector.getByText('缓存命中',{exact:true}).count(),0)
 await close()
 await page.getByRole('button',{name:'列设置',exact:true}).click()
 await page.getByLabel('User-Agent (UA)',{exact:true}).check()
 await page.getByTestId('log-table').locator('th[data-column="user_agent"]').waitFor({state:'attached'})
 await page.getByTestId('log-copy-user_agent').getByText('Mozilla/5.0 FixtureBrowser/1.0',{exact:true}).waitFor()
 for(const [label,key] of [['绘图日志','drawing'],['任务日志','task']]){
  await category(label)
  await openRow(page.getByRole('row').filter({has:page.getByRole('button',{name:'详情',exact:true})}).first())
  assert.equal(await inspector.getAttribute('data-category'),key)
  await textIn(inspector,'任务执行信息').waitFor()
  assert.equal(await inspector.getByTestId('billing-formula').count(),0)
  assert.doesNotMatch(await inspector.innerText(),/never-export-this-secret/)
  await close()
 }
 await page.getByRole('button',{name:'经营总览',exact:true}).click()
 await page.getByRole('button',{name:/HTTP 429/}).click({timeout:45000})
 await dialog.getByRole('button',{name:'日志下钻',exact:true}).click()
 const errorList=dialog.getByTestId('log-table')
 await errorList.getByTestId('log-copy-upstream_request_id').click()
 await page.waitForFunction(async()=>await navigator.clipboard.readText()==='up-1')
 await errorList.getByTestId('log-row-whitespace').click()
 await inspector.waitFor({state:'visible',timeout:45000})
 await inspector.getByText('up-1',{exact:true}).waitFor()
 await close()
 assert.deepEqual(errors,[])
 console.log('PASS log inspector desktop/mobile billing, formula, error/login/drawing/task layouts, collapsible diagnostics and keyboard close')
}finally{await browser.close()}
