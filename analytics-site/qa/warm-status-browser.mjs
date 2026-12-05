// Real Portal frontend, mocked cache-status responses; no warm or PG mutation.
import assert from 'node:assert/strict'
import {createRequire} from 'node:module'
import path from 'node:path'
const require=createRequire(path.join(process.env.ANALYTICS_BROWSER_MODULE_DIR,'package.json'))
const {chromium}=require('playwright-core')
const browser=await chromium.launch({executablePath:process.env.CHROME_BIN,headless:true,args:['--no-sandbox']})
const page=await browser.newPage({viewport:{width:1440,height:1000}})
const origin=process.env.ANALYTICS_E2E_URL||'http://127.0.0.1:3004'
const errors=[]
page.on('pageerror',e=>errors.push(e.message))
let hot=[{preset:'today',overview:true,ranking:false},{preset:'yesterday',overview:false,ranking:true},{preset:'7d',overview:false,ranking:false},{preset:'30d',overview:false,ranking:false,overview_warming:true},{preset:'60d',overview:false,ranking:false}]
let daily=[{preset:'2026-11-30',overview:true,ranking:false}]
try{
 await page.route('**/api/analytics/v1/me',route=>route.fulfill({json:{role:'admin',mode:'demo'}}))
 await page.route('**/api/analytics/v1/status',route=>route.fulfill({json:{mode:'demo',redis_ok:true,sync:{paused:true,running:false}}}))
 await page.route('**/api/analytics/v1/preaggregates',route=>route.fulfill({json:{snapshot:{snapshot_id:'fixture'},coverage:{fact_days:60,rank_days:60,overview_days:60,missing_days:[]},hot,daily_hot:daily,jobs:[],warm_policy:{auto_enabled:true,days:60},daily_warm:{state:'idle'},auto_warm:{state:'running'}}}))
 await page.goto(origin)
 await page.locator('aside').getByRole('button',{name:'预聚合与缓存',exact:true}).click()
 const panel=page.locator('section',{has:page.getByRole('heading',{name:'热点窗口缓存',exact:true})})
 await panel.getByText('自动预热开启',{exact:true}).waitFor()
 const row=name=>panel.getByRole('row').filter({has:page.getByRole('cell',{name,exact:true})})
 const cells=async name=>(await row(name).getByRole('cell').allTextContents()).map(v=>v.trim())
 await row('近30天').getByText('预热中',{exact:true}).waitFor()
 assert.deepEqual(await cells('近30天'),['近30天','预热中','冷缓存'])
 assert.deepEqual(await cells('近60天'),['近60天','冷缓存','冷缓存'])
 assert.deepEqual(await cells('今天'),['今天','已缓存','冷缓存'])
 // A later poll shows the completed key and the next precise target.
 hot=hot.map(v=>v.preset==='30d'?{...v,overview:true,overview_warming:false}:v.preset==='60d'?{...v,ranking_warming:true}:v)
 await row('近60天').getByText('预热中',{exact:true}).waitFor({timeout:12000})
 assert.deepEqual(await cells('近30天'),['近30天','已缓存','冷缓存'])
 assert.deepEqual(await cells('近60天'),['近60天','冷缓存','预热中'])
 // Preemption clears the marker without inventing a successful result.
 hot=hot.map(v=>({...v,overview_warming:false,ranking_warming:false}))
 daily=[{preset:'2026-11-30',overview:true,ranking:false,ranking_warming:true}]
 await page.getByRole('row').filter({has:page.getByRole('cell',{name:'2026-11-30',exact:true})}).getByText('预热中',{exact:true}).waitFor({timeout:12000})
 assert.deepEqual(await cells('近60天'),['近60天','冷缓存','冷缓存'])
 assert.equal(await panel.getByText('预热中',{exact:true}).count(),0)
 assert.deepEqual(errors,[])
 console.log('PASS exact cache warming badges, completed results, preemption and daily cache display')
}finally{await browser.close()}
