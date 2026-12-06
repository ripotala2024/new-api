// Actual Portal build, mocked governance API; no database mutation.
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'
import path from 'node:path'

const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
const page=await browser.newPage({viewport:{width:1440,height:1000}})
const origin=process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004'
const base='**/api/analytics/v1/admin/error-governance'
const fp='status_code=503, No available providers'
const longFingerprint='status_code=400, The encrypted content for item cmp_'+ '0123456789abcdef'.repeat(16) + ' could not be verified. Reason: encrypted content could not be decrypted or parsed.'
const now=Math.floor(Date.now()/1000)-60
const errors=[],requests=[],overviewRequests=[]
const latestMinute=Math.floor(now/60)*60
async function assertFingerprintWrapped(cell){
 const result=await cell.evaluate(el=>{
  const bounds=el.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(el)
  const fragments=[...range.getClientRects()].filter(r=>r.width>0)
  return {whiteSpace:getComputedStyle(el).whiteSpace,within:fragments.every(r=>r.left>=bounds.left-2&&r.right<=bounds.right+2),lines:fragments.length,tableLayout:getComputedStyle(el.closest('table')).tableLayout}
 })
 assert.equal(result.whiteSpace,'pre-wrap');assert.equal(result.tableLayout,'fixed');assert.ok(result.within,'fingerprint text must stay inside its own column');assert.ok(result.lines>1,'long unbroken IDs must wrap')
}
let cluster={state:'idle'},records=[],audits=[],rules=[],embeddedMode=false,overviewOnly=false
let drillBody=null,drillReleases=0
let overviewView={id:'overview-old',state:'ready',snapshot_id:'local-snapshot',start:latestMinute-3600,end:latestMinute,bucket_seconds:300,total:700,unknown:0,missing_fingerprint:0,distribution:[{code:'503',count:700}],buckets:[{stamp:latestMinute-300,code:'503',count:700}],slices_done:1,slices_total:1}
page.on('pageerror',e=>errors.push(e.message))
try{
 await page.route('**/api/analytics/v1/me',route=>route.fulfill({json:{role:overviewOnly?'embed-error-overview':embeddedMode?'embed-error-governance':'admin',mode:'demo'}}))
 await page.route('**/api/analytics/v1/status',route=>route.fulfill({json:{mode:'demo',redis_ok:true,detail_text_enabled:false}}))
 await page.route(base,route=>{
  if(embeddedMode){const h=route.request().headers();assert.equal(h['x-analytics-embed-session'],'fixture-session');assert.equal(h['x-analytics-embed-frame'],'fixture-frame');assert.equal(h['x-analytics-embed'],'1')}
  return route.fulfill({json:{available:true,write_enabled:true,cluster_source:'duckdb',now,data_as_of:now,coverage_start:now-7*86400,snapshot_id:'local-snapshot',text_enabled:false,cluster,records,audit_total:audits.length,rules}})
 })
 await page.route('**/api/analytics/v1/embed/session',route=>{
  const scope=overviewOnly?'error-overview':'error-governance'
  assert.deepEqual(route.request().postDataJSON(),{skey:'fixture-ticket',frame:'fixture-frame',page:scope})
  return route.fulfill({json:{role:'embed-'+scope,page:scope,session:'fixture-session',expires_in_seconds:1800}})
 })
 await page.route(base+'/clusters',route=>{
  const body=route.request().postDataJSON()
  requests.push(['cluster',body])
  cluster={id:'job-1',state:'running',start:body.start,end:body.end,scan_stamp:body.start,slices_done:1,slices_total:4,backfill:body.backfill,scanned:1000,total:700,groups:1,batches:1,rate:900,last_ms:110,batch_size:body.batch_size,interval_ms:body.interval_ms,items:[]}
  return route.fulfill({status:202,json:cluster})
 })
 await page.route(base+'/clusters/control',route=>{
  const body=route.request().postDataJSON()
  requests.push(['control',body])
  if(body.action==='pause')cluster={...cluster,state:'paused',reason:'manual'}
  if(body.action==='resume')cluster={...cluster,state:'running',reason:''}
  return route.fulfill({json:cluster})
 })
 await page.route(base+'/rules',route=>{
  const body=route.request().postDataJSON();requests.push(['rule',body])
  if(body.action==='disable'){rules=rules.map(r=>r.id===body.id?{...r,enabled:false,next_run:0}:r);return route.fulfill({json:rules[0]})}
  assert.equal(body.action,'save');assert.equal(body.fingerprint,fp);assert.equal(body.interval_minutes,10)
  assert.equal(body.confirm,body.enabled?'ENABLE AUTO CLEANUP':'')
  rules=[{id:'rule-1',fingerprint:fp,interval_minutes:10,enabled:body.enabled,cursor:now,next_run:now+600,last_deleted:0,last_state:'waiting'}]
  return route.fulfill({json:rules[0]})
 })
 await page.route(base+'/preview',route=>{
  const body=route.request().postDataJSON()
  requests.push(['preview',body])
  records=[{id:'plan-1',state:'ready',phase:'confirm',fingerprint:fp,count:700,candidate_count:710,receipt_skipped:10,scanned:700,start:body.start,end:body.end,batch_size:1000,interval_ms:1000,created_at:now}]
  audits=[{id:'audit-long-fingerprint',state:'success',phase:'done',fingerprint:longFingerprint,count:1,deleted:1,skipped:0,created_at:now,finished_at:now}]
  return route.fulfill({status:202,json:records[0]})
 })
 await page.route(base+'/audit?*',route=>route.fulfill({json:{items:audits,total:audits.length,offset:0,limit:50,retention_days:7}}))
 await page.route(base+'/drilldown',route=>{
  drillBody=route.request().postDataJSON()
  return route.fulfill({status:202,json:{id:'drill-job',waiter_id:'drill-waiter',state:'running',done:0,total:1}})
 })
 await page.route(base+'/drilldown/drill-job?*',route=>route.fulfill({json:{id:'drill-job',state:'success',result:{...drillBody,total:700,users:{items:[{site:'local',id:'1',name:'alice',count:700}],groups:1,other:0},tokens:{items:[{site:'local',id:'10',name:'work-token',count:700}],groups:1,other:0},channels:{items:[{site:'local',id:'20',name:'provider-a',count:700}],groups:1,other:0}}}}))
 await page.route(base+'/drilldown/drill-job/release',route=>{drillReleases++;return route.fulfill({json:{released:true}})})
 await page.route(base+'/overview',route=>{
  if(route.request().method()==='POST'){
   const body=route.request().postDataJSON();overviewRequests.push(body)
   overviewView={...overviewView,id:'overview-'+overviewRequests.length,start:body.start,end:body.end,bucket_seconds:300,buckets:[{stamp:Math.floor((body.end-60)/300)*300,code:'503',count:700}]}
   return route.fulfill({json:overviewView})
  }
  return route.fulfill({json:{available:true,coverage_start:now-7*86400,data_as_of:now,snapshot_id:'local-snapshot',view:overviewView}})
 })
 await page.route(base+'/alerts',route=>route.fulfill({json:{available:true,health:'disabled',rules:[],events:[]}}))
 await page.goto(origin)
 await page.locator('aside').getByRole('button',{name:'错误归因',exact:true}).click()
 await page.getByRole('tab',{name:'错误概览',exact:true}).waitFor()
 await page.getByRole('img',{name:'HTTP 状态码错误日志占比环图'}).waitFor()
 await page.getByRole('img',{name:'按时间分桶的错误日志数量趋势图'}).waitFor()
 assert.deepEqual(overviewRequests,[{start:latestMinute-86400,end:latestMinute}],'opening ignores a previous one-hour server result')
 assert.ok(await page.getByRole('button',{name:'最近24小时',exact:true}).evaluate(el=>el.classList.contains('bg-accent')))
 const trendLegend=page.locator('[aria-label="趋势图例"]')
 await trendLegend.getByRole('button',{name:'HTTP 503',exact:true}).click()
 assert.equal(await trendLegend.getByRole('button',{name:'HTTP 503',exact:true}).getAttribute('aria-pressed'),'true')
 await page.getByRole('button',{name:'查看当前范围来源',exact:true}).click()
 await page.getByTestId('error-drilldown').getByText('alice',{exact:true}).waitFor()
 assert.deepEqual(drillBody,{overview_id:overviewView.id,snapshot_id:'local-snapshot',code:'503',start:latestMinute-86400,end:latestMinute})
 await page.getByTestId('error-drilldown').getByText('work-token',{exact:true}).waitFor()
 await page.getByTestId('error-drilldown').getByText('provider-a',{exact:true}).waitFor()
 await page.getByRole('button',{name:'关闭下钻',exact:true}).click()
 await page.locator('svg[aria-label="按时间分桶的错误日志数量趋势图"] rect[role="button"]').first().click()
 await page.getByTestId('error-drilldown').getByText('alice',{exact:true}).waitFor()
 assert.equal(drillBody.code,'503');assert.ok(drillBody.end-drillBody.start<=300)
 await page.getByRole('button',{name:'关闭下钻',exact:true}).click()
 await Promise.all([page.waitForResponse(resp=>resp.url().endsWith('/admin/error-governance/overview')&&resp.request().method()==='POST'),page.getByRole('button',{name:'最近6小时',exact:true}).click()])
 await page.getByRole('img',{name:'HTTP 状态码错误日志占比环图'}).waitFor()
 assert.deepEqual(overviewRequests.at(-1),{start:latestMinute-21600,end:latestMinute})
 await page.getByRole('tab',{name:'指纹分析',exact:true}).click()
 await page.getByRole('tab',{name:'错误概览',exact:true}).click()
 await page.getByRole('img',{name:'HTTP 状态码错误日志占比环图'}).waitFor()
 assert.equal(overviewRequests.length,2,'switching tabs must preserve the chosen interval')
 await page.getByRole('tab',{name:'指纹分析',exact:true}).click()
 await page.getByRole('heading',{name:'本地 DuckDB 错误聚类',exact:true}).waitFor()
 const scan=page.getByRole('button',{name:'本地统计错误',exact:true})
 await page.waitForFunction(()=>[...document.querySelectorAll('button')].some(b=>b.textContent.trim()==='本地统计错误'&&!b.disabled))
 assert.equal(await page.getByText('正文归档未开启，无法聚类',{exact:false}).count(),0)
 await scan.click()
 await page.getByRole('progressbar',{name:'本地 DuckDB 分片进度'}).waitFor()
 assert.equal(requests[0][0],'cluster')
 assert.equal(requests[0][1].end-requests[0][1].start,86400)
 assert.equal(requests[0][1].batch_size,1000)
 assert.equal(requests[0][1].interval_ms,1000)
 assert.equal(requests[0][1].backfill,false,'normal statistics must not read PG')
 assert.equal(await scan.isDisabled(),true)
 await page.getByRole('button',{name:'暂停统计（本批结束后）',exact:true}).click()
 await page.getByText('手动暂停',{exact:true}).waitFor()
 assert.equal(requests[1][1].action,'pause')
 await page.getByRole('button',{name:'继续统计',exact:true}).click()
 await page.getByRole('button',{name:'暂停统计（本批结束后）',exact:true}).waitFor()
 assert.equal(requests[2][1].action,'resume')
 cluster={...cluster,state:'ready',slices_done:4,scan_stamp:cluster.end,finished_at:now,missing:2,legacy_missing:2,items:[{fingerprint:fp,count:700,status:'503',first:cluster.start,last:cluster.end-1,cleanable:true},{fingerprint:'[REDACTED]',count:1,status:'401',first:cluster.start,last:cluster.end-1,cleanable:false},{fingerprint:longFingerprint,count:1,status:'400',first:cluster.start,last:cluster.end-1,cleanable:false}]}
 await page.getByRole('button',{name:'刷新状态',exact:true}).click()
 await page.getByText('还有 2 条历史错误尚未提取指纹。',{exact:false}).waitFor()
 const longRow=page.locator('table.eg-clusters tbody tr').filter({hasText:longFingerprint})
 await longRow.waitFor()
 await assertFingerprintWrapped(longRow.locator('td').first())
 assert.equal(await longRow.locator('td').nth(1).innerText(),'400')
 assert.equal(await longRow.getByRole('button',{name:'PG 清理预检',exact:true}).isDisabled(),true)
 await page.setViewportSize({width:390,height:844})
 await assertFingerprintWrapped(longRow.locator('td').first())
 const narrow=await longRow.evaluate(el=>{const table=el.closest('table'),wrap=table.parentElement;return {client:wrap.clientWidth,scroll:wrap.scrollWidth,viewport:window.innerWidth}})
 assert.ok(narrow.client<=narrow.viewport&&narrow.scroll>narrow.client,'narrow tables scroll inside their own container')
 await page.setViewportSize({width:1440,height:1000})
 const target=page.getByRole('row').filter({hasText:fp})
 await target.getByRole('button',{name:'PG 清理预检',exact:true}).waitFor()
 const actions=await target.locator('.eg-actions').evaluate(el=>{const box=el.getBoundingClientRect(),buttons=[...el.querySelectorAll('button')].map(b=>b.getBoundingClientRect());return {count:buttons.length,sameRow:buttons.every(b=>Math.abs(b.top-buttons[0].top)<2),contained:buttons.every(b=>b.left>=box.left-1&&b.right<=box.right+1)}})
 assert.equal(actions.count,3);assert.ok(actions.sameRow&&actions.contained,'desktop fingerprint actions must fit on one row')
 assert.equal(await page.getByRole('row').filter({hasText:'[REDACTED]'}).getByRole('button',{name:'PG 清理预检',exact:true}).isDisabled(),true)
 await target.getByRole('button',{name:'PG 清理预检',exact:true}).click()
 await page.getByText('PG 预检完成：700 条',{exact:true}).waitFor()
 await page.getByText('历史候选 710 条 · 回执跳过 10 条 · 本次 PG 核验 700 条',{exact:true}).waitFor()
 const auditLong=page.locator('.error-governance table:not(.eg-clusters) tbody tr').filter({hasText:longFingerprint}).getByText(longFingerprint,{exact:true})
 await auditLong.waitFor();await assertFingerprintWrapped(auditLong)
 const auditPanel=page.locator('section',{has:page.getByRole('heading',{name:'清理审计（最近7天）',exact:true})})
 assert.equal(await auditPanel.locator('tbody tr').count(),1,'current preview must not enter history')
 assert.deepEqual(requests[3],['preview',{cluster_id:'job-1',fingerprint:fp,start:cluster.start,end:cluster.end}])
 assert.equal(await page.getByRole('button',{name:'确认开始删除',exact:true}).isDisabled(),true)
 await page.getByRole('tab',{name:'指纹分析',exact:true}).click()
 assert.equal(await page.getByLabel('强制重新核验（仅在 PG 数据恢复等情况下使用，将重置当前数据源的本地回执）').isChecked(),false)
 assert.equal(await scan.isDisabled(),true,'a ready deletion plan must prevent concurrent scan')
 assert.deepEqual(errors,[])
 // A per-fingerprint rule is disabled by default, and enabling requires explicit authorization.
 await target.getByRole('button',{name:'定时清理',exact:true}).click()
 const editor=page.getByTestId('error-auto-rule-editor')
 const enabled=editor.getByLabel('启用定时清理',{exact:true})
 assert.equal(await enabled.isChecked(),false)
 assert.equal(await editor.getByRole('spinbutton').inputValue(),'10')
 await enabled.check()
 assert.equal(await editor.getByRole('button',{name:'保存规则',exact:true}).isDisabled(),true)
 await editor.getByLabel('请输入 ENABLE AUTO CLEANUP').fill('ENABLE AUTO CLEANUP')
 await editor.getByRole('button',{name:'保存规则',exact:true}).click()
 await page.getByRole('button',{name:'停用规则',exact:true}).waitFor()
 assert.equal(rules[0].enabled,true)
 await page.getByRole('button',{name:'停用规则',exact:true}).click()
 await page.getByText('已停用',{exact:true}).waitFor()
 assert.equal(rules[0].enabled,false)
 // Reopen as the root-only embedded page, retaining the server-side plan.
 embeddedMode=true
 await page.goto(origin+'/?embed=1&page=error-governance&frame=fixture-frame#skey=fixture-ticket')
 await page.getByRole('img',{name:'HTTP 状态码错误日志占比环图'}).waitFor()
 assert.deepEqual(overviewRequests.at(-1),{start:latestMinute-86400,end:latestMinute},'new embedded session defaults to 24 hours')
 assert.equal(overviewRequests.length,3)
 await page.getByRole('tab',{name:'清理管理',exact:true}).click()
 await page.getByText('PG 预检完成：700 条',{exact:true}).waitFor()
 assert.equal(await page.locator('aside').count(),0)
 assert.equal(await page.getByRole('button',{name:'确认开始删除',exact:true}).isDisabled(),true)
 assert.equal(new URL(page.url()).hash,'','one-time ticket must be removed from URL')
 assert.deepEqual(errors,[])
 assert.ok(drillReleases>=1,'drilldown must release its waiter')
 // The monitoring view has a narrower ticket and never mounts governance controls.
 overviewOnly=true
 const unexpected=[]
 page.on('request',req=>{
  if(!overviewOnly)return
  const pathname=new URL(req.url()).pathname
  const root='/api/analytics/v1/admin/error-governance'
  if(pathname.startsWith(root)&&pathname!==root+'/overview'&&!pathname.startsWith(root+'/drilldown'))unexpected.push(pathname)
 })
 await page.setViewportSize({width:390,height:844})
 await page.goto(origin+'/?embed=1&page=error-overview&frame=fixture-frame#skey=fixture-ticket')
 await page.getByRole('img',{name:'HTTP 状态码错误日志占比环图'}).waitFor()
 await page.getByRole('img',{name:'按时间分桶的错误日志数量趋势图'}).waitFor()
 assert.equal(await page.getByRole('tablist',{name:'错误归因'}).count(),0)
 for(const name of ['设告警','查看错误指纹','确认开始删除','取消统计']){
  assert.equal(await page.getByRole('button',{name,exact:true}).count(),0)
 }
 assert.ok(await page.getByRole('button',{name:'最近24小时',exact:true}).evaluate(el=>el.classList.contains('bg-accent')))
 await page.locator('[aria-label="趋势图例"]').getByRole('button',{name:'HTTP 503',exact:true}).click()
 await page.getByRole('button',{name:'查看当前范围来源',exact:true}).click()
 await page.getByTestId('error-drilldown').getByText('alice',{exact:true}).waitFor()
 await page.getByTestId('error-drilldown').getByText('work-token',{exact:true}).waitFor()
 await page.getByTestId('error-drilldown').getByText('provider-a',{exact:true}).waitFor()
 assert.equal(drillBody.code,'503')
 assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth+2),'mobile overview must not overflow viewport')
 await page.getByRole('button',{name:'关闭下钻',exact:true}).click()
 assert.deepEqual(unexpected,[])
 assert.deepEqual(errors,[])
 console.log('PASS error attribution drilldown, compact actions, default 24h, separate seven-day audit and existing cleanup controls')
}finally{await browser.close()}
