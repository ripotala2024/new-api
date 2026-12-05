// Log-detail presentation helpers. No eval, request replays, or billing writes.
function billingNumber(value) {
  if ((typeof value !== 'number' && typeof value !== 'string') || String(value).trim()==='') return undefined
  const n=Number(value)
  return Number.isFinite(n)&&n>=0?n:undefined
}
function count(value) {
  const n=billingNumber(value)
  return Number.isSafeInteger(n)?n:undefined
}
function parseTieredTokenPrices(expression, matchedTier) {
  // Accept only the visual editor's v1 token-price grammar; never execute an expression.
  if(typeof expression!=='string'||expression.length>8192||typeof matchedTier!=='string'||!matchedTier) return
  let remaining=expression.trim().replace(/^v1:\s*/,'')
  const literal=String.raw`(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?`
  const condition=String.raw`(?:p|c|len)\s*(?:<=|>=|<|>)\s*${literal}`
  const clause=new RegExp(String.raw`^(?:(${condition}(?:\s*&&\s*${condition})*)\s*\?\s*)?tier\(\s*"([^"\\\r\n]+)"\s*,\s*([^()]*)\)`)
  const term=new RegExp(String.raw`^\s*(p|c|cr|cc|cc1h)\s*\*\s*(${literal})\s*`)
  function parseTerms(body) {
    const prices=new Map()
    let rest=body.trim()
    while(rest){
      const m=term.exec(rest)
      if(!m||prices.has(m[1]))return
      const price=billingNumber(m[2])
      if(price===undefined)return
      prices.set(m[1],price)
      rest=rest.slice(m[0].length).trim()
      if(!rest)break
      if(!rest.startsWith('+')||!rest.slice(1).trim())return
      rest=rest.slice(1).trim()
    }
    return prices.size?prices:undefined
  }
  const tiers=new Map(),used=new Set()
  let conditional=false
  while(remaining){
    const m=clause.exec(remaining)
    if(!m){
      // The editor uses an unlabelled zero-cost fallback for a single conditional tier.
      const zero=conditional?parseTerms(remaining):undefined
      if(!zero||[...zero].some(([key,price])=>!['p','c'].includes(key)||price!==0))return
      for(const key of zero.keys())used.add(key)
      remaining=''
      break
    }
    if(tiers.has(m[2]))return
    const prices=parseTerms(m[3])
    if(!prices)return
    tiers.set(m[2],prices)
    for(const key of prices.keys())used.add(key)
    remaining=remaining.slice(m[0].length).trim()
    conditional=Boolean(m[1])
    if(!conditional){
      if(remaining)return
      break
    }
    if(!remaining.startsWith(':')||!remaining.slice(1).trim())return
    remaining=remaining.slice(1).trim()
  }
  const selected=tiers.get(matchedTier)
  return selected?{selected,used}:undefined
}
export function previewTieredBilling(b,d) {
  // This is a display-only breakdown for simple recorded token tiers, not a settlement replay.
  if(b.mode!=='tiered'||d.is_task===true||d.task_id!=null||!['inclusive','anthropic'].includes(b.usage_semantic))return
  const parsed=parseTieredTokenPrices(b.expression,b.matched_tier)
  const group=billingNumber(b.group_ratio),prompt=count(b.prompt_tokens),completion=count(b.completion_tokens)
  if(!parsed||group===undefined||prompt===undefined||completion===undefined)return
  const {selected,used}=parsed,claude=b.usage_semantic==='anthropic'
  const values={p:prompt,c:completion}
  if(used.has('cr')){
    const read=count(b.cache_read)
    if(read===undefined)return
    values.cr=read
    if(!claude)values.p-=read
  }
  if(used.has('cc')||used.has('cc1h')){
    const aggregate=count(d.cache_creation_tokens),normalized=count(b.cache_write)
    const five=count(d.cache_creation_tokens_5m),one=count(d.cache_creation_tokens_1h)
    if([[d.cache_creation_tokens,aggregate],[b.cache_write,normalized],[d.cache_creation_tokens_5m,five],[d.cache_creation_tokens_1h,one]].some(([raw,n])=>raw!=null&&n===undefined))return
    if(claude){
      // Claude's tiered settlement uses explicit TTL buckets, not the aggregate.
      const split=(five??0)+(one??0)
      if(aggregate===undefined&&normalized===undefined&&five===undefined&&one===undefined)return
      if(Math.max(aggregate??0,normalized??0)!==split&&Math.max(aggregate??0,normalized??0)>0)return
      values.cc=five??0
      values.cc1h=one??0
    }else{
      if((five??0)>0||(one??0)>0||used.has('cc1h'))return
      // New API omits a zero cache-write count for non-Claude logs. Require
      // a recorded cache-read field before relying on that omission.
      if(aggregate===undefined&&normalized===undefined&&count(d.cache_tokens)===undefined)return
      if(aggregate!==undefined&&normalized!==undefined&&aggregate!==normalized)return
      values.cc=aggregate??normalized??0
      if(used.has('cc'))values.p-=values.cc
    }
  }
  if(values.p<0||!Number.isSafeInteger(values.p))return
  const labels={p:['input',claude?'非缓存输入':'输入（未单独计价部分）'],c:['output','输出'],cr:['cache_read','缓存读取'],cc:[claude?'cache_write_5m':'cache_write',claude?'缓存创建 · 5 分钟':'缓存创建'],cc1h:['cache_write_1h','缓存创建 · 1 小时']}
  const lines=[]
  let original=0,total=0
  for(const [variable,price] of selected){
    const quantity=values[variable]
    if(!Number.isSafeInteger(quantity)||quantity<0)return
    const amount=quantity*price/1e6
    original+=amount
    total+=amount*group
    const [key,label]=labels[variable]
    lines.push({key,label,quantity,unit:'million_tokens',unit_price_usd:price,usd:amount*group,display:''})
  }
  if(!Number.isFinite(original)||!Number.isFinite(total))return
  return {lines,original,total}
}
export function formatBillingUnitPrice(value, rate){
  const usd=billingNumber(value),r=billingNumber(rate)
  if(usd===undefined||r===undefined||r===0||!Number.isFinite(usd*r))return '—'
  const price=usd*r
  if(price>0&&price<1e-12)return '¥'+price.toPrecision(8)
  return new Intl.NumberFormat('zh-CN',{style:'currency',currency:'CNY',minimumFractionDigits:6,maximumFractionDigits:12}).format(price)
}
