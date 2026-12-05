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
