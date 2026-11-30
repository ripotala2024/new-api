import assert from 'node:assert/strict'
import {pgMaintenanceAdvice} from '../web/src/pg-maintenance-advice.ts'

const now=1796000000
const logs={estimated_rows:10000,visible_pct:98,dead_rows:12,modified_since_analyze:15,request_id_exists:true,request_id_stats:true,last_autovacuum:now-3600,last_analyze:now-1800}
const settings=['vacuum','analyze'].flatMap(operation=>[
 {name:`autovacuum_${operation}_threshold`,value:'50'},
 {name:`autovacuum_${operation}_scale_factor`,value:'0.01'}
])
const report={checked_at:now,connected:true,sections:{logs:{ok:true,data:logs},settings:{ok:true,data:settings}}}
const result=pgMaintenanceAdvice(report,now)
assert.equal(result.vacuum.skip,true)
assert.equal(result.analyze.skip,true)
assert.equal(result.ran.vacuum,logs.last_autovacuum)
for(const unavailable of [{...report,refresh_deferred:true},{...report,checked_at:now-121},null]){
 const result=pgMaintenanceAdvice(unavailable,now)
 assert.equal(result.vacuum.skip,false)
 assert.equal(result.analyze.label,'无法判断')
}
const changed=pgMaintenanceAdvice({...report,sections:{...report.sections,logs:{ok:true,data:{...logs,dead_rows:150,request_id_stats:false}}}},now)
assert.equal(changed.vacuum.skip,false)
assert.equal(changed.analyze.label,'列统计缺失')
const noPermission=pgMaintenanceAdvice({...report,sections:{logs:{ok:true,data:{...logs,request_id_stats:null}}}},now)
assert.equal(noPermission.analyze.label,'无法判断')
assert.equal(noPermission.vacuum.skip,false)
console.log('PASS: 已维护、刷新过期、权限缺失和需要评估的情况')
