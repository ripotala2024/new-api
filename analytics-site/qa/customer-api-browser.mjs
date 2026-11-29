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
 console.log('Chromium '+browser.version()+' · 1440 × 1000')
})
after(async()=>{await browser?.close()})

// 使用真实的 Portal 构建，只替换会话和状态的 HTTP 响应。
async function openPortal(t,enabled){
 const page=await browser.newPage({viewport:{width:1440,height:1000}})
 t.after(()=>page.close())
 const errors=[],responses=[]
 page.on('pageerror',error=>errors.push(error.message))
 page.on('response',response=>{
  const url=new URL(response.url())
  if(url.pathname.startsWith('/api/'))responses.push([url.pathname,response.status()])
 })
 t.after(()=>console.log(JSON.stringify({responses,errors})))
 await page.route('**/api/analytics/v1/me',route=>route.fulfill({json:{role:'admin',mode:'demo'}}))
 let active=enabled
 await page.route('**/api/analytics/v1/status',route=>route.fulfill({json:{mode:'demo',customer_api_available:active,redis_ok:true}}))
 await page.route('**/api/analytics/v1/admin/customer-api',route=>route.fulfill({json:{ranking:{enabled:active},log_detail:{enabled:active},lane:{enabled:active}}}))
 await page.goto(origin)
 await page.getByText('隔离数据环境',{exact:true}).waitFor()
 await page.getByText('Redis 正常',{exact:true}).waitFor()
 return {page,errors,responses,setEnabled:value=>{active=value}}
}

const apiMenu=page=>page.locator('aside').getByRole('button',{name:'API 服务',exact:true})
const heading=(page,name)=>page.getByRole('heading',{level:1,name,exact:true})

async function capture(page,name){
 if(artifactDir)await page.screenshot({path:path.join(artifactDir,name+'.png')})
 console.log(JSON.stringify({name,heading:await page.locator('main h1').allTextContents(),nav:await page.locator('aside nav button').allTextContents()}))
}

test('对客 API 关闭时侧栏不显示入口',async t=>{
 const {page,errors}=await openPortal(t,false)
 await page.getByRole('button',{name:'系统设置',exact:true}).waitFor()
 await capture(page,'customer-api-off')
 assert.equal(await apiMenu(page).count(),0,'关闭时不应显示「API 服务」')
 assert.deepEqual(errors,[])
})

test('对客 API 启用后点击入口进入 API 服务页',async t=>{
 const {page,errors,responses,setEnabled}=await openPortal(t,true)
 const started=Date.now()
 await apiMenu(page).click()
 try{
  await heading(page,'API 服务').waitFor({timeout:3000})
  await page.getByRole('heading',{name:'接口文档',exact:true}).waitFor()
  await page.getByText('已启用',{exact:true}).first().waitFor()
 }finally{
  console.log('点击至页面确认或失败：'+(Date.now()-started)+' ms')
  await capture(page,'customer-api-click')
 }
 assert.ok(responses.some(([url,status])=>url==='/api/analytics/v1/admin/customer-api'&&status===200))
 assert.deepEqual(errors,[])
 setEnabled(false)
 await page.getByRole('button',{name:'刷新',exact:true}).click()
 await heading(page,'经营总览').waitFor()
 assert.equal(await apiMenu(page).count(),0,'运行状态关闭后不应保留入口')
 await capture(page,'customer-api-disabled-again')
})
