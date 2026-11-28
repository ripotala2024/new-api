// Mock only the read-only health endpoint; no maintenance SQL is executed.
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'
import path from 'node:path'
const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
const page=await browser.newPage({viewport:{width:1440,height:1000}})
let requests=0,writes=0
await page.route('**/api/analytics/v1/status',async route=>{
 const response=await route.fetch()
 if(!response.ok())return route.fulfill({response})
 const status=await response.json()
 return route.fulfill({response,json:{...status,mode:'mirror',sync:{...status.sync,paused:true,running:false,bulk_checkpoint:null}}})
})
await page.route('**/api/analytics/v1/admin/pg-health**',async route=>{
 if(route.request().method()!=='GET'){writes++;return route.fulfill({status:405,json:{error:'unexpected write'}})}
 requests++
 return route.fulfill({json:{checked_at:1700000000,connected:true,source_site:'fixture',sections:{
  identity:{ok:true,data:{database:'new-api',version:'15.18',in_recovery:false,read_only:true,pg_stat_statements_installed:true}},
  settings:{ok:true,data:[{name:'work_mem',value:'4096',unit:'kB',source:'default',context:'user',pending_restart:false},{name:'autovacuum',value:'on',source:'default',context:'sighup',pending_restart:false},{name:'autovacuum_analyze_scale_factor',value:'0.1',source:'default',context:'sighup',pending_restart:false}]},
  logs:{ok:true,data:{estimated_rows:7930000,total_bytes:8800000000,index_bytes:1000000000,visible_pct:74.43,request_id_exists:true,request_id_stats:null,autovacuum_options:{autovacuum_vacuum_scale_factor:'0.02'}}},
  indexes:{ok:true,data:{total:1,items:[{table:'tasks',name:'task_update',method:'btree',valid:true,partial:false,keys:['updated_at','id'],scans:1,size_bytes:1024}]}},
  activity:{ok:true,data:{full_visibility:false,other_clients:4,active_clients:null,open_transactions:null,idle_in_transaction:null,active_autovacuum:null,logs_conflicting_locks:0,logs_vacuum_running:null}}
 }}})
})
try{
 await page.goto(process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004')
 await page.getByLabel('管理员密码').fill(process.env.ANALYTICS_ADMIN_PASSWORD)
 await page.getByRole('button',{name:'登录分析中心'}).click()
 await page.getByRole('button',{name:'系统设置',exact:true}).click()
 assert.equal(requests,0,'health auto-polled before opening its tab')
 await page.getByRole('tab',{name:'PG 健康与维护'}).click()
 const center=page.getByTestId('pg-health-center')
 await center.getByText('74.43%',{exact:true}).waitFor()
 await center.getByText('权限不足',{exact:true}).waitFor()
 assert.equal(requests,1)
 await center.getByRole('button',{name:'PG 参数',exact:true}).click()
 await center.getByText('work_mem',{exact:true}).waitFor()
 await center.getByRole('button',{name:'索引检查',exact:true}).click()
 await center.getByText('task_update',{exact:true}).waitFor()
 await center.getByRole('button',{name:'部署配置',exact:true}).click()
 await center.getByText('需 Kuboard 核对',{exact:true}).first().waitFor()
 assert.equal(requests,1,'subtab repeated source checks')
 const refreshed=page.waitForResponse(r=>r.url().endsWith('/admin/pg-health')&&r.ok())
 await center.getByRole('button',{name:'刷新检测',exact:true}).click()
 await refreshed
 await center.getByRole('button',{name:'刷新检测',exact:true}).waitFor()
 assert.equal(requests,2)
 // Default-enabled feature remains gated on secure authorization. Also test emergency disable.
 await page.route('**/api/analytics/v1/admin/pg-maintenance',async route=>{
  assert.equal(route.request().method(),'GET')
  return route.fulfill({json:{enabled:true,secure_entry_ready:false,hold:false,records:[]}})
 })
 await center.getByRole('button',{name:'停服维护执行',exact:true}).click()
 await center.getByText('可用 · 执行需授权',{exact:true}).waitFor()
 assert.ok(await center.getByRole('button',{name:'执行停服维护',exact:true}).isDisabled())
 assert.ok(await center.getByLabel('目标 PG 主机',{exact:true}).isDisabled())
 await page.unroute('**/api/analytics/v1/admin/pg-maintenance')
 await page.route('**/api/analytics/v1/admin/pg-maintenance',route=>route.fulfill({json:{enabled:false,hold:false,records:[]}}))
 await center.getByRole('button',{name:'刷新状态',exact:true}).click()
 await center.getByText('已禁用',{exact:true}).waitFor()
 assert.equal(await center.getByRole('button',{name:'执行停服维护',exact:true}).count(),0)
 assert.equal(writes,0)
 console.log('PASS PG health settings tab, permission uncertainty, index and deployment hints')
}finally{await browser.close()}
