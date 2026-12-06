import assert from 'node:assert/strict'
import {test} from 'node:test'
import {previewTieredBilling,formatBillingUnitPrice} from '../web/src/billing-formula.mjs'

function runCases(assert, preview, unitPrice){
 const b={mode:'tiered',usage_semantic:'anthropic',prompt_tokens:168,completion_tokens:6,cache_read:188906,cache_write:933,group_ratio:0.88,expression:'v1:tier("base", p * 5 + c * 25 + cr * 0.5 + cc * 6.25)',matched_tier:'base'}
 const d={cache_creation_tokens:933,cache_creation_tokens_5m:933,cache_tokens:188906}
 let result=preview(b,d)
 assert.ok(result)
 assert.ok(Math.abs(result.total*6.9-0.614937246)<1e-12)
 assert.deepEqual(result.lines.map(x=>[x.key,x.quantity,x.unit_price_usd]),[['input',168,5],['output',6,25],['cache_read',188906,0.5],['cache_write_5m',933,6.25]])
 assert.match(unitPrice(5,6.9),/34\.500000$/)
 assert.match(unitPrice(6.25,6.9),/43\.125000$/)
 assert.equal(preview({...b,group_ratio:0},d).total,0)
 assert.equal(preview({...b,group_ratio:undefined},d),undefined)
 assert.equal(preview({...b,matched_tier:'unknown'},d),undefined)
 assert.equal(preview({...b,cache_read:undefined},d),undefined)
 assert.equal(preview(b,{cache_creation_tokens:933}),undefined)
 assert.equal(preview({...b,expression:b.expression+' * (header("x") == "fast" ? 2 : 1)'},d),undefined)
 assert.equal(preview({...b,expression:'tier("base", p * 5 + c * 25 + img * 2)'},d),undefined)
 assert.equal(preview({...b,expression:'v2:tier("base", p * 5)'},d),undefined)
 assert.equal(preview({...b,expression:'len <= 200000 ? tier("base", p * 5) : tier("base", p * 6)'},d),undefined)
 assert.equal(preview(b,{...d,is_task:true}),undefined)
 assert.equal(preview({...b,expression:'tier("base", p * 5 + c * 25 +)'},d),undefined)
 result=preview({...b,usage_semantic:'inclusive',prompt_tokens:1000,completion_tokens:20,cache_read:200,cache_write:0,expression:'len <= 500 ? tier("small", p * 2e+0 + c * 5) : tier("base", p * 3 + c * 10 + cr * 0.1)'},{cache_tokens:200})
 assert.equal(result.lines[0].quantity,800)
 result=preview({...b,usage_semantic:'inclusive',prompt_tokens:1000,completion_tokens:20,cache_read:200,cache_write:0,matched_tier:'small',expression:'len <= 2000 ? tier("small", p * 2 + c * 5) : tier("base", p * 3 + c * 10 + cr * 0.1)'},{cache_tokens:200})
 assert.equal(result.lines[0].quantity,800) // normalization sees all tiers, not only the matched one
 result=preview({...b,cache_write:1000,expression:'tier("base", p * 5 + c * 25 + cr * 0.5 + cc * 6.25 + cc1h * 10)'},{cache_creation_tokens:1000,cache_creation_tokens_5m:933,cache_creation_tokens_1h:67,cache_tokens:188906})
 assert.equal(result.lines.at(-1).quantity,67)
 assert.equal(preview({...b,expression:'tier("base", p * 5 + c * 25 + cr * 0.5 + cc * 6.25)'},{cache_creation_tokens:933,cache_creation_tokens_5m:800,cache_tokens:188906}),undefined)
}

test('recorded tier values, Anthropic TTL splits, inclusive usage, zero ratio and conservative fallbacks',()=>runCases(assert,previewTieredBilling,formatBillingUnitPrice))

test('reported GPT tiers and Shanghai weekday peak rules',()=>{
 const b={mode:'tiered',usage_semantic:'inclusive',prompt_tokens:1000,completion_tokens:20,cache_read:200,group_ratio:0.3,matched_tier:'baseShort',expression:'len <= 272000 ? tier("baseShort", p * 5 + c * 30 + cr * 0.5 + cc * 6.25) : tier("baseLong", p * 10 + c * 45 + cr * 1 + cc * 12.5)'}
 const d={cache_tokens:200}
 const short=previewTieredBilling(b,d)
 assert.ok(short)
 assert.deepEqual(short.lines.map(x=>[x.key,x.quantity,x.unit_price_usd]),[['input',800,5],['output',20,30],['cache_read',200,0.5],['cache_write',0,6.25]])
 assert.ok(Math.abs(short.total-0.00141)<1e-12)
 const long=previewTieredBilling({...b,matched_tier:'baseLong'},d)
 assert.equal(long.lines[0].unit_price_usd,10)
 assert.equal(long.lines[0].quantity,800)
 assert.ok(Math.abs(long.total-0.00273)<1e-12)
 const dynamic={...b,group_ratio:1,matched_tier:'base',expression:'(tier("base", p * 0.144928 + c * 0.579711 + cr * 0.002899 + cc * 0.144928)) * (weekday("Asia/Shanghai") >= 1 && weekday("Asia/Shanghai") < 6 && hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12 ? 2 : 1) * (weekday("Asia/Shanghai") >= 1 && weekday("Asia/Shanghai") < 6 && hour("Asia/Shanghai") >= 14 && hour("Asia/Shanghai") < 18 ? 2 : 1)'}
 const cases=[
  ['2026-12-04T00:59:59Z',1,1],
  ['2026-12-04T01:00:00Z',2,1],
  ['2026-12-04T03:59:59Z',2,1],
  ['2026-12-04T04:00:00Z',1,1],
  ['2026-12-04T06:00:00Z',1,2],
  ['2026-12-04T09:59:59Z',1,2],
  ['2026-12-04T10:00:00Z',1,1],
  ['2026-12-05T02:00:00Z',1,1],
 ]
 for(const [timestamp,morning,afternoon] of cases){
   const result=previewTieredBilling(dynamic,d,Date.parse(timestamp)/1000)
   assert.ok(result,timestamp)
   assert.deepEqual(result.timeRules.map(r=>r.factor),[morning,afternoon],timestamp)
   assert.equal(result.timeFactor,morning*afternoon)
   assert.equal(result.estimatedTotal,result.total*morning*afternoon)
   assert.equal(result.lines[0].quantity,800)
 }
 const missing=previewTieredBilling(dynamic,d)
 assert.ok(missing.total>0)
 assert.equal(missing.estimatedTotal,undefined)
 assert.ok(missing.timeRules.every(r=>r.factor===undefined))
 const invalid=previewTieredBilling({...dynamic,expression:dynamic.expression.replaceAll('Asia/Shanghai','Invalid/Zone')},d,Date.parse(cases[1][0])/1000)
 assert.ok(invalid.total>0)
 assert.equal(invalid.estimatedTotal,undefined)
 assert.equal(previewTieredBilling({...dynamic,expression:dynamic.expression+' * (header("test") == "x" ? 2 : 1)'},d),undefined)
 assert.equal(previewTieredBilling({...dynamic,expression:dynamic.expression+' * 3'},d),undefined)
 const free=previewTieredBilling({...dynamic,group_ratio:0},d,Date.parse(cases[1][0])/1000)
 assert.equal(free.estimatedTotal,0)
})

test('OpenAI 12-hour cache write pricing uses recorded or built-in fallback rates', () => {
  const billing = {
    mode: 'tiered',
    usage_semantic: 'inclusive',
    prompt_tokens: 1000,
    completion_tokens: 100,
    cache_read: 100,
    cache_write: 300,
    group_ratio: 1,
    matched_tier: 'base',
  }
  const details = {cache_tokens: 100, cache_creation_tokens: 300, cache_creation_tokens_12h: 200}
  const lines = (expression, log = details) =>
    previewTieredBilling({...billing, expression}, log)?.lines.map(line => [line.key, line.quantity])
  assert.deepEqual(lines('tier("base", p * 2 + cr * 0.2 + cc * 2.5 + cc12h * 5)'), [
    ['input', 600], ['cache_read', 100], ['cache_write', 100], ['cache_write_12h', 200],
  ])
  assert.deepEqual(lines('tier("base", p * 2 + cr * 0.2 + cc * 2.5)'), [
    ['input', 600], ['cache_read', 100], ['cache_write', 500],
  ])
  assert.deepEqual(lines('tier("base", p * 2 + cr * 0.2)'), [
    ['input', 1100], ['cache_read', 100],
  ])
  assert.equal(lines('tier("base", p * 2 + cc12h * 5)', {...details, cache_creation_tokens_12h: 301}), undefined)
})
