import assert from 'node:assert/strict'
import {automaticRefreshDue,bulkImportActive} from '../web/src/refresh-policy.mjs'
const last=1_000_000
for(let ms=0;ms<120_000;ms+=5_000)assert.equal(automaticRefreshDue(last+ms,last,120),false)
assert.equal(automaticRefreshDue(last+120_000,last,120),true)
assert.equal(automaticRefreshDue(last+120_000,last,180),false)
assert.equal(automaticRefreshDue(last+180_000,last,180),true)
assert.equal(automaticRefreshDue(last+119_999,last,5),false)
assert.equal(automaticRefreshDue(last+119_999,last,'invalid'),false)
assert.equal(automaticRefreshDue(last+1_000,last,120,last+500),true)
assert.equal(automaticRefreshDue(last+2_000,last+1_000,120,last+500),false)
for(const state of ['running','stopping','success','failed','interrupted','stopped'])assert.equal(bulkImportActive({sync:{bulk_import:{state}}}),state==='running'||state==='stopping')
console.log('PASS independent refresh cadence, bulk completion bypass, canonical status')
