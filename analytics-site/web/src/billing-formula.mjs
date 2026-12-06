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
function splitTimeRules(expression) {
  let body=expression.trim().replace(/^v1:\s*/,'')
  if(!body.startsWith('('))return {body,rules:[]}
  function groupAt(source){
    if(!source.startsWith('('))return
    let depth=0,quoted=false,escaped=false
    for(let i=0;i<source.length;i++){
      const ch=source[i]
      if(quoted){
        if(escaped)escaped=false
        else if(ch==='\\')escaped=true
        else if(ch==='"')quoted=false
        continue
      }
      if(ch==='"'){quoted=true;continue}
      if(ch==='(')depth++
      else if(ch===')'&&--depth===0)return {inner:source.slice(1,i),rest:source.slice(i+1).trim()}
    }
  }
  const first=groupAt(body)
  if(!first)return
  body=first.inner.trim()
  let rest=first.rest
  const rules=[]
  const num=String.raw`(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?`
  const choice=new RegExp(String.raw`^([\s\S]+?)\s*\?\s*(${num})\s*:\s*(${num})$`)
  const compare=/^(weekday|hour|minute|month|day)\(\s*"([A-Za-z0-9_+./-]{1,128})"\s*\)\s*(<=|>=|==|!=|<|>)\s*(\d{1,3})$/
  while(rest){
    if(!rest.startsWith('*')||rules.length>=16)return
    const part=groupAt(rest.slice(1).trim())
    if(!part)return
    const ternary=choice.exec(part.inner.trim())
    if(!ternary)return
    const yes=billingNumber(ternary[2]),no=billingNumber(ternary[3])
    if(yes===undefined||no===undefined)return
    const conditions=[]
    for(const raw of ternary[1].split(/\s*&&\s*/)){
      const m=compare.exec(raw.trim())
      if(!m||conditions.length>=16)return
      const n=Number(m[4])
      const bounds={weekday:[0,6],hour:[0,23],minute:[0,59],month:[1,12],day:[1,31]}
      if(n<bounds[m[1]][0]-1||n>bounds[m[1]][1]+1)return
      conditions.push({field:m[1],zone:m[2],op:m[3],value:n})
    }
    rules.push({expression:ternary[1].trim(),conditions,yes,no})
    rest=part.rest
  }
  return {body,rules}
}
function previewTimeRules(rules,createdAt){
  // created_at is logged after settlement; this is only an estimate.
  // Never use the current time or reverse-engineer the recorded quota.
  if(!rules.length)return {rules:[],factor:1}
  const seconds=count(createdAt)
  const date=seconds!==undefined&&seconds>0&&seconds<=253402300799?new Date(seconds*1000):undefined
  const cache=new Map(),weekdays=['Sun','Mon','Tue','Wed','Thu','Fri','Sat']
  function partsFor(zone){
    if(cache.has(zone))return cache.get(zone)
    if(!date)return
    try{
      const parts=Object.fromEntries(new Intl.DateTimeFormat('en-US',{timeZone:zone,weekday:'short',month:'numeric',day:'numeric',hour:'numeric',minute:'numeric',hourCycle:'h23'}).formatToParts(date).map(p=>[p.type,p.value]))
      const result={weekday:weekdays.indexOf(parts.weekday),hour:Number(parts.hour),minute:Number(parts.minute),month:Number(parts.month),day:Number(parts.day)}
      if(result.weekday<0||Object.values(result).some(v=>!Number.isInteger(v)))return
      cache.set(zone,result)
      return result
    }catch{return}
  }
  function compare(a,op,b){
    switch(op){
      case '<':return a<b
      case '<=':return a<=b
      case '>':return a>b
      case '>=':return a>=b
      case '==':return a===b
      case '!=':return a!==b
    }
  }
  const estimates=rules.map(rule=>{
    const values=rule.conditions.map(c=>{
      const p=partsFor(c.zone)
      return p===undefined?undefined:compare(p[c.field],c.op,c.value)
    })
    const factor=values.some(v=>v===undefined)?undefined:values.every(Boolean)?rule.yes:rule.no
    return {expression:rule.expression,yes:rule.yes,no:rule.no,factor}
  })
  const factor=estimates.every(r=>r.factor!==undefined)?estimates.reduce((n,r)=>n*r.factor,1):undefined
  return {rules:estimates,factor:Number.isFinite(factor)?factor:undefined}
}
function parseTieredTokenPrices(expression, matchedTier) {
  // Accept only the visual editor's v1 token-price grammar; never execute an expression.
  if(typeof expression!=='string'||expression.length>8192||typeof matchedTier!=='string'||!matchedTier) return
  const split=splitTimeRules(expression)
  if(!split)return
  let remaining=split.body
  const literal=String.raw`(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?`
  const condition=String.raw`(?:p|c|len)\s*(?:<=|>=|<|>)\s*${literal}`
  const clause=new RegExp(String.raw`^(?:(${condition}(?:\s*&&\s*${condition})*)\s*\?\s*)?tier\(\s*"([^"\\\r\n]+)"\s*,\s*([^()]*)\)`)
  const term=new RegExp(String.raw`^\s*(p|c|cr|cc|cc1h|cc12h)\s*\*\s*(${literal})\s*`)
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
  return selected?{selected,used,timeRules:split.rules}:undefined
}
export function previewTieredBilling(b,d,createdAt) {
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
  const twelve=count(d.cache_creation_tokens_12h)
  if(d.cache_creation_tokens_12h!=null&&twelve===undefined)return
  if(used.has('cc')||used.has('cc1h')||used.has('cc12h')||(twelve??0)>0){
    const aggregate=count(d.cache_creation_tokens),normalized=count(b.cache_write)
    const five=count(d.cache_creation_tokens_5m),one=count(d.cache_creation_tokens_1h)
    if([[d.cache_creation_tokens,aggregate],[b.cache_write,normalized],[d.cache_creation_tokens_5m,five],[d.cache_creation_tokens_1h,one]].some(([raw,n])=>raw!=null&&n===undefined))return
    if(claude){
      if((twelve??0)>0||used.has('cc12h'))return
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
      const totalWrites = aggregate ?? normalized ?? 0
      const longWrites = twelve ?? 0
      if (longWrites > totalWrites) return
      const separateLongWrites = used.has('cc12h')
      values.cc12h = separateLongWrites ? longWrites : 0
      if (separateLongWrites) values.p -= longWrites

      // The gateway bills an unpriced 12h write twice at the short-write
      // rate, or twice at the input rate when no cache-write rate is used.
      const shortWrites = totalWrites - longWrites
      const unpricedLongWrites = separateLongWrites ? 0 : longWrites
      values.cc = shortWrites + 2 * unpricedLongWrites
      if (used.has('cc')) values.p -= shortWrites + unpricedLongWrites
      else values.p += unpricedLongWrites
    }
  }
  if(values.p<0||!Number.isSafeInteger(values.p))return
  const labels={p:['input',claude?'非缓存输入':'输入（未单独计价部分）'],c:['output','输出'],cr:['cache_read','缓存读取'],cc:[claude?'cache_write_5m':'cache_write',claude?'缓存创建 · 5 分钟':'缓存创建'],cc1h:['cache_write_1h','缓存创建 · 1 小时'],cc12h:['cache_write_12h','缓存创建 · 12 小时']}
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
  const time=previewTimeRules(parsed.timeRules,createdAt)
  const estimatedTotal=time.factor!==undefined?total*time.factor:undefined
  return {lines,original,total,timeRules:time.rules,timeFactor:time.factor,estimatedTotal:Number.isFinite(estimatedTotal)?estimatedTotal:undefined}
}
export function formatBillingUnitPrice(value, rate){
  const usd=billingNumber(value),r=billingNumber(rate)
  if(usd===undefined||r===undefined||r===0||!Number.isFinite(usd*r))return '—'
  const price=usd*r
  if(price>0&&price<1e-12)return '¥'+price.toPrecision(8)
  return new Intl.NumberFormat('zh-CN',{style:'currency',currency:'CNY',minimumFractionDigits:6,maximumFractionDigits:12}).format(price)
}
