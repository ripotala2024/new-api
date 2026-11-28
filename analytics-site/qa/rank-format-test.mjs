import assert from 'node:assert/strict'
import {compactTokens,exactNumber,percentage} from '../web/src/rank-format.mjs'
for(const [input,expected] of [
 [0,'0'],[999,'999'],[1000,'1K'],[12500,'12.5K'],
 [1250000,'1.25M'],[2345000000,'2.35B'],[1200000000000,'1.2T'],
 [999999,'1M'],[999999999,'1B'],[-1250000,'-1.25M'],
 ['123456789012345678','123.46P'],[null,'—'],[undefined,'—'],['','—'],['bad','—']
]) assert.equal(compactTokens(input),expected,String(input))
assert.equal(exactNumber('123456789012345678'),'123,456,789,012,345,678')
assert.equal(exactNumber('9007199254740993'),'9,007,199,254,740,993')
assert.equal(exactNumber('-9007199254740993'),'-9,007,199,254,740,993')
assert.equal(compactTokens('9007199254740993'),'9.01P')
assert.equal(exactNumber(0),'0')
assert.equal(exactNumber(null),'—')
assert.equal(percentage(0),'0.00%')
assert.equal(percentage(.0125),'1.25%')
assert.equal(percentage(.000001),'<0.01%')
assert.equal(percentage(null),'—')
console.log('PASS decimal token units, rounding boundaries, exact values, zero and missing data')
