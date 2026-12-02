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

// 夹具字段与后端 runtimeFieldView 的 JSON 一致；后端只在旧版字段仍可能生效时返回 legacy 行。
const legacyField=(key,label,value,source,editable)=>({key,group:'api',label,apply:'restart',kind:'text',secret:false,value,active_value:value,configured:true,active_configured:true,source,locked:false,pending:false,editable,legacy:true})
const legacyConfig={version:3,active_version:3,restart_required:false,encrypted:false,broken:false,directory:'/data/.runtime-config',history:[],fields:[
 {key:'ANALYTICS_CUSTOMER_API_ENABLED',group:'api',label:'启用对客 API',apply:'restart',kind:'choice',secret:false,choices:['0','1'],value:'',active_value:'',configured:false,active_configured:false,source:'default',locked:false,pending:false,editable:true},
 {...legacyField('ANALYTICS_SELF_RANKING_ENABLED','旧版个人排行开关','1','portal',true),kind:'choice',choices:['0','1']},
 legacyField('ANALYTICS_SELF_RANKING_AUTH_ORIGIN','旧版个人排行鉴权地址','https://legacy.example.test','portal',true),
 legacyField('ANALYTICS_SELF_RANKING_SOURCE_FROM','旧版个人排行保留起点','2024-01-01','environment',false),
]}

test('旧版对客配置只读显示，Portal 旧值可清除',async t=>{
 const {page,errors}=await openPortal(t,false)
 const previews=[]
 await page.route('**/api/analytics/v1/admin/config',route=>route.fulfill({json:legacyConfig}))
 await page.route('**/api/analytics/v1/admin/config/preview',route=>{
  previews.push(route.request().postDataJSON())
  return route.fulfill({json:{version:3,restart_required:true,changes:[],tests_required:[],active_changes:[{key:'customer_api.ranking',label:'个人排行实际状态',from:'启用 · 鉴权 https://legacy.example.test · 起点 2024-01-01 · 最大延迟 300 秒',to:'关闭',apply:'restart',secret:false}]}})
 })
 await page.locator('aside').getByRole('button',{name:'系统设置',exact:true}).click()
 await page.getByRole('navigation',{name:'配置分类'}).getByRole('button',{name:'对客 API'}).click()
 const row=key=>page.locator('section.grid',{has:page.locator('code',{hasText:new RegExp('^'+key+'$')})})
 const origin=row('ANALYTICS_SELF_RANKING_AUTH_ORIGIN')
 await origin.getByText('旧版独立配置，只读').waitFor()
 assert.equal(await page.getByRole('combobox',{name:'启用对客 API'}).inputValue(),'','统一开关显示为沿用旧部署配置')
 assert.equal(await origin.getByRole('textbox').count(),0,'旧版字段不能直接改值')
 assert.equal(await row('ANALYTICS_SELF_RANKING_ENABLED').getByText('当前生效：启用').count(),1)
 assert.equal(await row('ANALYTICS_SELF_RANKING_SOURCE_FROM').getByRole('button',{name:'清除旧版 Portal 值'}).count(),0,'部署来源的旧值只能在部署清单删除')
 await origin.scrollIntoViewIfNeeded()
 await capture(page,'customer-api-legacy-rows')
 await origin.getByRole('button',{name:'清除旧版 Portal 值'}).click()
 await origin.getByText('保存后恢复部署值或内置默认值').waitFor()
 await page.getByRole('button',{name:'预览并保存（1）',exact:true}).click()
 await page.getByText('个人排行实际状态',{exact:true}).waitFor()
 await capture(page,'customer-api-legacy-clear')
 assert.deepEqual(previews,[{expected_version:3,changes:{ANALYTICS_SELF_RANKING_AUTH_ORIGIN:null}}])
 assert.deepEqual(errors,[])
})

test('设置中心使用说明默认折叠，展开后可见',async t=>{
 const {page,errors}=await openPortal(t,false)
 await page.route('**/api/analytics/v1/admin/config',route=>route.fulfill({json:legacyConfig}))
 await page.locator('aside').getByRole('button',{name:'系统设置',exact:true}).click()
 const guide=page.locator('details',{has:page.locator('summary',{hasText:'使用说明：配置来源、生效方式与部署项'})})
 await guide.waitFor()
 assert.equal(await guide.getAttribute('open'),null,'说明默认折叠')
 // Assert the current teaching content instead of the removed legacy copy button.
 const guideContent=guide.getByText('配置目录：',{exact:false})
 assert.equal(await guideContent.count(),1,'教学内容存在')
 assert.equal(await guideContent.isVisible(),false,'折叠时不展示教学内容')
 await capture(page,'runtime-config-guide-collapsed')
 await guide.locator('summary').click()
 await guideContent.waitFor()
 assert.notEqual(await guide.getAttribute('open'),null,'展开状态已生效')
 await capture(page,'runtime-config-guide-open')
 assert.deepEqual(errors,[])
})

test('默认管理员 SK 嵌入只展示诊断，不再要求密钥及部署解锁',async t=>{
 const {page,errors}=await openPortal(t,false)
 const config={...legacyConfig,encrypted:false,fields:[],embed:{available:true,secure_cookies:false,authentication:'source-admin-sk'}}
 await page.route('**/api/analytics/v1/admin/config',route=>route.fulfill({json:config}))
 let checked
 await page.route('**/api/analytics/v1/admin/config/test',route=>{checked=route.request().postDataJSON();return route.fulfill({json:{ok:true,scope:'embed-source-replay'}})})
 await page.locator('aside').getByRole('button',{name:'系统设置',exact:true}).click()
 await page.getByRole('navigation',{name:'配置分类'}).getByRole('button',{name:'鉴权与集成',exact:true}).click()
 const panel=page.getByTestId('embed-config-panel')
 await panel.getByText('默认可用',{exact:true}).waitFor()
 assert.equal(await panel.locator('input').count(),0)
 await panel.getByRole('button',{name:'检查来源认证与 Redis 防重放'}).click()
 await page.getByText('来源 PG 鉴权字段与 Redis 防重放检查通过；真实管理员换票仍需从运管站验证',{exact:true}).waitFor()
 assert.equal(checked.test_group,'embed')
 assert.deepEqual(checked.changes,{})
 assert.deepEqual(errors,[])
})
