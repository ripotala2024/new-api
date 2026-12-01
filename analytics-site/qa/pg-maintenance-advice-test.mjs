import assert from 'node:assert/strict'
import {pgMaintenanceAdvice} from '../web/src/pg-maintenance-advice.ts'
const now=1796000000
const report={checked_at:now,connected:true,sections:{logs:{ok:true,data:{last_autovacuum:now-3600,last_analyze:now-1800}}},maintenance_advice:{vacuum:{state:'not_needed',reason:'未超阈值'},analyze:{state:'recommended',reason:'列统计缺失'}}}
const result=pgMaintenanceAdvice(report,now)
assert.equal(result.vacuum.allowed,false)
assert.equal(result.vacuum.reason,'未超阈值')
assert.equal(result.analyze.allowed,true)
assert.equal(result.ran.vacuum,now-3600)
for(const unavailable of [{...report,refresh_deferred:true},{...report,checked_at:now-121},{...report,checked_at:now+1},{...report,maintenance_advice:undefined},null]){
 const result=pgMaintenanceAdvice(unavailable,now)
 assert.equal(result.vacuum.allowed,false)
 assert.equal(result.analyze.allowed,false)
 assert.equal(result.analyze.label,'无法判断')
}
console.log('PASS: 后端建议、过期检查及未知状态')

const low=pgMaintenanceAdvice({...report,maintenance_advice:{...report.maintenance_advice,vacuum:{state:'recommended',reason:'可见页低于90%'}}},now)
assert.equal(low.vacuum.allowed,true)
const recheck=pgMaintenanceAdvice({...report,maintenance_advice:{...report.maintenance_advice,vacuum:{state:'recheck',reason:'刚维护，等待复检'}}},now)
assert.equal(recheck.vacuum.allowed,false)
assert.equal(recheck.vacuum.label,'等待复检')
