// Visual regression of the real Portal with synthetic large rank results.
// Keep real auth, query creation and navigation; stub only rank job results.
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
let drillToken
page.on('pageerror',e=>errors.push(e.message))
const base={quota:50000000,original_quota:75000000,request_count:1000,error_count:10,error_rate:.01,prompt_tokens:2345000000,completion_tokens:1250000,cache_tokens:12500,cache_creation_tokens:0,avg_use_time:1.25,retry_success_count:15,retry_failed_count:3,direct_error_count:2}
const names={user:{username:'alice',user_id:1},token:{token_name:'test-token',token_id:'9007199254740993',username:'alice',group_name:'default'},group:{group_name:'default'},model:{model_name:'test-model'},channel:{channel_name:'Fixture A',channel_id:2},'token-model':{model_name:'test-model'}}
const payload=(dimension,offset=0)=>({total:51,items:[
 {...base,...names[dimension]},
 ...(offset?[]:[{...base,...names[dimension],quota:0,original_quota:0,request_count:1,error_count:0,error_rate:0,prompt_tokens:999,completion_tokens:999999,cache_tokens:null,cache_creation_tokens:'9007199254740993',retry_success_count:0,retry_failed_count:0,direct_error_count:0}])
]})
await page.route('**/api/analytics/v1/query-jobs',async route=>{
 const req=route.request()
 if(req.method()!=='POST')return route.continue()
 const body=req.postDataJSON()
 if(body.operation==='rankings')return route.fulfill({json:{id:'rank-ui-bundle',state:'success',phase:'done',result:Object.fromEntries(Object.keys(names).filter(d=>d!=='token-model').map(d=>[d,payload(d)]))}})
 if(body.operation==='ranking'){
  if(body.dimension==='token-model')drillToken=body.token_id
  return route.fulfill({json:{id:'rank-ui-page',state:'success',phase:'done',result:payload(body.dimension,body.offset)}})
 }
 return route.continue()
})
try{
 await page.goto(process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004')
 await page.getByLabel('管理员密码').fill(process.env.ANALYTICS_ADMIN_PASSWORD)
 await page.getByRole('button',{name:'登录分析中心'}).click()
 await page.getByText('消耗金额（人民币）',{exact:true}).first().waitFor({timeout:45000})
 await page.getByRole('button',{name:'分类排行',exact:true}).click()
 const table=page.getByTestId('rank-table')
 await table.waitFor()
 for(const [dim,label] of [['user','用户'],['token','令牌'],['group','分组'],['model','模型'],['channel','渠道']]){
  await page.getByRole('button',{name:label+'排行',exact:true}).click()
  await page.locator('[data-testid="rank-table"][data-dimension="'+dim+'"]').waitFor()
  const row=table.getByTestId('rank-row').first()
  for(const section of ['费用','请求质量','Token 用量','缓存用量','性能','错误与重试'])assert.ok(await table.getByRole('columnheader').filter({hasText:section}).count())
  for(const [key,value] of [['prompt_tokens','2.35B'],['completion_tokens','1.25M'],['cache_tokens','12.5K'],['cache_creation_tokens','0'],['error_rate','1.00%']])assert.equal(await row.getByTestId('rank-copy-'+key).innerText(),value)
  assert.match(await row.getByTestId('rank-copy-prompt_tokens').getAttribute('title'),/2,345,000,000 Token/)
  assert.match(await row.getByTestId('rank-copy-error_count').getAttribute('class'),/rt-bad/)
  assert.match(await row.getByTestId('rank-copy-retry_success_count').getAttribute('class'),/rt-good/)
  assert.match(await table.getByTestId('rank-row').nth(1).getByTestId('rank-copy-error_count').getAttribute('class'),/rt-muted/)
  assert.equal(await table.getByTestId('rank-row').nth(1).locator('[data-field="cache_tokens"]').innerText(),'—')
  const huge=table.getByTestId('rank-row').nth(1).getByTestId('rank-copy-cache_creation_tokens')
  assert.equal(await huge.innerText(),'9.01P')
  assert.match(await huge.getAttribute('title'),/9,007,199,254,740,993 Token/)
 }
 await page.getByRole('button',{name:'用户排行',exact:true}).click()
 await table.getByTestId('rank-row').first().getByTestId('rank-copy-prompt_tokens').click()
 await page.waitForFunction(async()=>await navigator.clipboard.readText()==='2345000000')
 await table.getByTestId('rank-row').nth(1).getByTestId('rank-copy-cache_creation_tokens').click()
 await page.waitForFunction(async()=>await navigator.clipboard.readText()==='9007199254740993')
 await page.getByTestId('rank-table-scroll').evaluate(el=>{el.scrollLeft=0})
 await page.screenshot({path:path.join(dir,'rank-desktop.png')})
 await page.getByRole('button',{name:'下一页',exact:true}).click()
 await page.waitForFunction(()=>document.querySelector('[data-testid="rank-position"]')?.textContent==='51')
 await page.getByRole('button',{name:'上一页',exact:true}).click()
 await page.waitForFunction(()=>document.querySelector('[data-testid="rank-position"]')?.textContent==='1')
 await page.getByRole('button',{name:'令牌排行',exact:true}).click()
 await table.getByTestId('rank-row').first().getByRole('button',{name:'模型明细'}).click()
 const dialog=page.getByRole('dialog')
 const drill=dialog.getByTestId('rank-table')
 await drill.waitFor()
 assert.equal(await drill.getAttribute('data-dimension'),'token-model')
 assert.equal(drillToken,'9007199254740993')
 assert.equal(await drill.getByTestId('rank-copy-prompt_tokens').first().innerText(),'2.35B')
 await page.screenshot({path:path.join(dir,'rank-model-detail.png')})
 await page.keyboard.press('Escape')
 await dialog.waitFor({state:'hidden'})
 await page.setViewportSize({width:390,height:844})
 const cards=page.getByTestId('rank-mobile-list')
 await cards.waitFor()
 assert.equal(await table.count(),0)
 for(const [dim,label] of [['user','用户'],['token','令牌'],['group','分组'],['model','模型'],['channel','渠道']]){
  await page.getByRole('button',{name:label+'排行',exact:true}).click()
  await page.locator('[data-testid="rank-mobile-list"][data-dimension="'+dim+'"]').waitFor()
  const row=cards.getByTestId('rank-mobile-row').first()
  for(const [key,value] of [['prompt_tokens','2.35B'],['completion_tokens','1.25M'],['cache_tokens','12.5K'],['error_rate','1.00%']])assert.equal(await row.getByTestId('rank-copy-'+key).innerText(),value)
  for(const width of [320,390,430]){
   await page.setViewportSize({width,height:640})
   const size=await cards.evaluate(el=>({scroll:el.scrollWidth,width:el.clientWidth,viewport:innerWidth}))
   assert.ok(size.scroll<=size.width+1&&size.width<=size.viewport,JSON.stringify(size))
  }
 }
 await page.getByRole('button',{name:'令牌排行',exact:true}).click()
 const tokenCard=cards.getByTestId('rank-mobile-row').first()
 await tokenCard.getByTestId('rank-copy-prompt_tokens').click()
 await page.waitForFunction(async()=>await navigator.clipboard.readText()==='2345000000')
 await tokenCard.locator('summary').click()
 assert.ok(await tokenCard.getByTestId('rank-copy-retry_success_count').isVisible())
 await tokenCard.getByRole('button',{name:'模型明细'}).click()
 await dialog.getByTestId('rank-mobile-list').waitFor()
 assert.equal(drillToken,'9007199254740993')
 await dialog.getByRole('button',{name:'关闭',exact:true}).click()
 await dialog.waitFor({state:'hidden'})
 await page.setViewportSize({width:390,height:844})
 await page.screenshot({path:path.join(dir,'rank-mobile.png')})
 assert.deepEqual(errors,[])
 console.log('PASS grouped rankings in five dimensions, compact tokens, exact copy, pagination, model drilldown and mobile scroll')
}finally{await browser.close()}
