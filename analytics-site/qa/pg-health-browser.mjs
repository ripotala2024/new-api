// 模拟 PG 健康与维护接口，不连接 PG 或执行维护 SQL。
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'
import path from 'node:path'
const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
const page=await browser.newPage({viewport:{width:1440,height:1000}})
let requests=0,writes=0,needed=true
const maintenanceAdvice=()=>needed?{state:'recommended',reason:'夹具建议执行维护'}:{state:'not_needed',reason:'夹具最新统计显示无需执行'}
await page.route('**/api/analytics/v1/status',async route=>{
 const response=await route.fetch()
 if(!response.ok())return route.fulfill({response})
 const status=await response.json()
 return route.fulfill({response,json:{...status,mode:'mirror',sync:{...status.sync,paused:true,running:false,bulk_checkpoint:null}}})
})
await page.route('**/api/analytics/v1/admin/pg-health**',async route=>{
 if(route.request().method()!=='GET'){writes++;return route.fulfill({status:405,json:{error:'unexpected write'}})}
 requests++
 return route.fulfill({json:{checked_at:Math.floor(Date.now()/1000),connected:true,source_site:'fixture',source_identity:'a'.repeat(64),maintenance_advice:{vacuum:maintenanceAdvice(),analyze:maintenanceAdvice()},sections:{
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
 // Maintenance: the target and account are shown, not typed; the password is
 // entered only in the confirmation dialog and nothing else is submitted.
 const target={host:'postgres',port:5432,database:'new-api'}
 let started=null,task=null,rejectStart=true
 await page.route('**/api/analytics/v1/admin/pg-maintenance',async route=>{
  assert.equal(route.request().method(),'GET')
  return route.fulfill({json:{enabled:true,user:'root',target,closed:false,active:!!task,records:task?[task]:[]}})
 })
 await page.route('**/api/analytics/v1/admin/pg-maintenance/start',async route=>{
  started=route.request().postDataJSON()
  if(rejectStart){needed=false;return route.fulfill({status:409,json:{error:'PG_MAINTENANCE_NOT_NEEDED'}})}
  task={id:'1'.repeat(32),action:started.action,state:'running',phase:'preflight',source_site:'fixture',source_identity:started.source_identity,target_host:'postgres',target_port:5432,database:'new-api',started_at:1700000000,cancel_requested:false,vacuum_complete:false,analyze_complete:false}
  return route.fulfill({status:202,json:task})
 })
 await center.getByRole('button',{name:'停服维护执行',exact:true}).click()
 await center.getByText('已开启',{exact:true}).waitFor()
 await center.getByText('postgres:5432/new-api',{exact:true}).waitFor()
 assert.equal(await center.getByRole('textbox').count(),0,'target, account and system identifier are not typed')
 const execute=center.getByRole('button',{name:'执行停服维护',exact:true})
 assert.ok(await execute.isDisabled(),'acknowledgements are required first')
 for(const box of await center.getByRole('checkbox').all())await box.check()
 assert.ok(await execute.isEnabled())
 await execute.click()
 const dialog=page.getByRole('dialog',{name:'确认执行 PG 维护'})
 await dialog.getByText('postgres:5432/new-api',{exact:true}).waitFor()
 const confirm=dialog.getByRole('button',{name:'确认执行',exact:true})
 assert.ok(await confirm.isDisabled(),'password is required in the dialog')
 await dialog.getByLabel('维护账号密码').fill('fixture-root-password')
 await confirm.click()
 await dialog.waitFor({state:'detached'})
 await page.getByRole('status').filter({hasText:'本次未启动维护'}).waitFor()
 await center.getByText('本次无需再次执行 VACUUM 或 ANALYZE。',{exact:false}).waitFor()
 assert.equal(await center.getByText('本次未启动维护',{exact:false}).count(),0,'提交反馈不插入维护面板')
 assert.equal(await center.getByText('最近维护任务',{exact:true}).count(),0)
 rejectStart=false;needed=true
 await center.getByRole('button',{name:'刷新 PG 检测',exact:true}).click()
 await execute.click()
 await dialog.getByLabel('维护账号密码').fill('fixture-root-password')
 await confirm.click()
 await center.getByText('最近维护任务',{exact:true}).waitFor()
 await center.getByRole('button',{name:'请求取消维护',exact:true}).waitFor()
 assert.deepEqual(Object.keys(started).sort(),['action','backup_verified','disk_wal_verified','password','source_identity','stopped'])
 assert.equal(started.password,'fixture-root-password')
 await dialog.waitFor({state:'detached'})
 // 成功记录不关闭入口，是否能执行仍由最新评估决定。
 await page.unroute('**/api/analytics/v1/admin/pg-maintenance')
 await page.route('**/api/analytics/v1/admin/pg-maintenance',route=>route.fulfill({json:{enabled:true,user:'root',target,active:false,records:[{...task,state:'success',phase:'done',finished_at:1700000100,vacuum_complete:true,analyze_complete:true}]}}))
 await center.getByRole('button',{name:'刷新状态',exact:true}).click()
 await center.getByText('上次维护已完成。入口仍开启',{exact:false}).waitFor()
 assert.equal(await execute.count(),1)
 await page.unroute('**/api/analytics/v1/admin/pg-maintenance')
 await page.route('**/api/analytics/v1/admin/pg-maintenance',route=>route.fulfill({json:{enabled:false,records:[]}}))
 await center.getByRole('button',{name:'刷新状态',exact:true}).click()
 await center.getByText('未开启',{exact:true}).waitFor()
 assert.equal(await execute.count(),0)
 assert.equal(writes,0)
 console.log('PASS PG health settings tab, permission uncertainty, index and deployment hints, maintenance confirmation')
}finally{await browser.close()}
