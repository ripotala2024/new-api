import React, {useContext} from 'react'
import {CurrencyContext,usdCny,quotaCny} from './currency'
import './log-detail.css'

type Obj=Record<string,any>
type BillingLine={key:string;label:string;quantity:number;unit:string;unit_price_usd?:number;usd:number;display:string}
type Billing={mode:string;status:string;reason?:string;funding_source?:string;recorded_quota:number;recorded_display:string;recorded_usd:number;recorded_original_quota?:number;group_ratio?:number;group_source?:string;model_ratio?:number;completion_ratio?:number;cache_ratio?:number;cache_creation_ratio?:number;model_price?:number;matched_tier?:string;expression?:string;usage_semantic:string;prompt_tokens?:number;completion_tokens?:number;uncached_input?:number;total_input?:number;cache_read?:number;cache_write?:number;lines:BillingLine[];original_usd?:number;recomputed_usd?:number;recomputed_display?:string;recomputed_quota?:number;difference_quota?:number;quota_per_unit:number;currency_rate:number;currency_symbol:string;tokens_mode:boolean}
const categories:Obj={common:'使用日志',login:'登录日志',drawing:'绘图日志',task:'任务日志'}
const types:Obj={1:'充值',2:'消费',3:'管理',4:'系统',5:'错误',6:'退款'}
const modes:Obj={ratio:'按 Token 倍率计费',per_call:'按次计费',tiered:'分层表达式计费',unavailable:'计费模式待核实',not_consumption:'非消费记录'}
const present=(v:any)=>v!==null&&v!==undefined&&v!==''
const numeric=(v:any):number|undefined=>present(v)&&Number.isFinite(Number(v))?Number(v):undefined
const num=(v:any,digits=3)=>numeric(v)===undefined?'—':Number(v).toLocaleString('zh-CN',{maximumFractionDigits:digits})
const ratio=(v:any)=>numeric(v)===undefined?'—':Number(v).toLocaleString('en-US',{minimumFractionDigits:2,maximumFractionDigits:6})+' ×'
const date=(v:any)=>numeric(v)!==undefined&&Number(v)>0?new Date(Number(v)*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'
const named=(name:any,id:any)=>present(name)?String(name)+(Number(id)>0?' · #'+id:''):Number(id)>0?'#'+id:''
function detailOf(row:Obj):Obj{try{const d=typeof row.detail==='string'?JSON.parse(row.detail):row.detail;return d&&typeof d==='object'&&!Array.isArray(d)?d:{}}catch{return {}}}
const iconPaths:Obj={
 bill:<><rect x="5" y="3" width="14" height="18" rx="2"/><path d="M8 7h8M8 11h2m4 0h2m-8 4h2m4 0h2m-8 3h2m4 0h2"/></>,
 usage:<path d="M4 19V9m5 10V4m6 15v-8m5 8V6"/>,
 user:<><circle cx="12" cy="7" r="4"/><path d="M4 21v-3a8 8 0 0 1 16 0v3"/></>,
 clock:<><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></>,
 route:<><rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/><path d="M10 6.5h7.5V14M6.5 10v7.5H14"/></>,
 alert:<><path d="m12 3 10 18H2zM12 9v4m0 4v.1"/></>,
 copy:<><rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V4H4v12h4"/></>,
 info:<><circle cx="12" cy="12" r="9"/><path d="M12 11v6m0-10h.01"/></>,
 shield:<><path d="m12 3 8 3v6c0 5-4 8-8 10-4-2-8-5-8-10V6z"/><path d="m8 12 3 3 5-6"/></>,
 activity:<path d="M3 12h4l3-7 4 14 3-7h4"/>,
 arrow:<path d="M5 12h14m-5-5 5 5-5 5"/>
}
function Glyph({name,size=18}:{name:string;size?:number}){return <svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" stroke="currentColor" strokeWidth="1.65" fill="none" strokeLinecap="round" strokeLinejoin="round">{iconPaths[name]||iconPaths.info}</svg>}
function Heading({title,icon,meta}:{title:string;icon:string;meta?:React.ReactNode}){return <div className="ld-section-heading"><span className="ld-icon"><Glyph name={icon}/></span><h3>{title}</h3>{meta&&<div className="ld-section-meta">{meta}</div>}</div>}
function Section({title,icon,meta,children}:{title:string;icon:string;meta?:React.ReactNode;children:React.ReactNode}){return <section className="ld-section"><Heading title={title} icon={icon} meta={meta}/>{children}</section>}
type Item={label:string;value:any;mono?:boolean;copy?:boolean;always?:boolean}
function Fields({items,onCopy}:{items:Item[];onCopy?:(text:string)=>void}){
 const visible=items.filter(item=>item.always||present(item.value))
 if(!visible.length)return <p className="ld-muted">日志未记录相关信息</p>
 return <dl className="ld-definitions">{visible.map((item,i)=><React.Fragment key={item.label+':'+i}><dt>{item.label}</dt><dd className={item.mono?'ld-mono':''}><span>{present(item.value)?String(item.value):'未记录'}</span>{item.copy&&present(item.value)&&onCopy&&<button type="button" className="ld-copy" aria-label={'复制'+item.label} title={'复制'+item.label} onClick={()=>onCopy(String(item.value))}><Glyph name="copy" size={14}/></button>}</dd></React.Fragment>)}</dl>
}
function Notice({children,kind='info'}:{children:React.ReactNode;kind?:'info'|'warn'|'good'}){
 return <div className={'ld-notice ld-notice-'+kind}><span className="ld-notice-icon"><Glyph name={kind==='warn'?'alert':'info'} size={17}/></span><div>{children}</div></div>
}
function MultiModelPanel({b,d,row}:{b?:Billing;d:Obj;row:Obj}){
 const m=d.multi_model_billing
 const valid=m&&m.version===1&&Array.isArray(m.items)&&m.items.length<=128
 const c={Rate:b?.currency_rate??1,QuotaPerUnit:b?.quota_per_unit??0}
 const money=(v:any)=>present(v)&&c.QuotaPerUnit>0?quotaCny(v,c):'—'
 const fields=[['输入','input_tokens'],['输出','output_tokens'],['缓存读取','cache_read_input_tokens'],['缓存创建','cache_creation_input_tokens'],['5m 缓存','cache_creation_5m_input_tokens'],['1h 缓存','cache_creation_1h_input_tokens']]
 const ratios=[['模型倍率','model_ratio'],['输出倍率','completion_ratio'],['缓存读倍率','cache_ratio'],['缓存创建倍率','cache_creation_ratio'],['5m 倍率','cache_creation_ratio_5m'],['1h 倍率','cache_creation_ratio_1h'],['分组倍率','group_ratio']]
 return <Section title="多模型费用明细" icon="bill" meta={valid?'Advisor × '+num(m.advisor_calls,0):undefined}>
  <div className="ld-billing-hero"><div className="ld-billing-label">日志记录总费用</div><div className="ld-amount ld-num">{money(row.quota)}</div><div className="ld-muted">{num(row.quota,0)} quota · {valid?'按原始换算单位展示':'明细未确认'}</div></div>
  <Notice kind={b?.status==='matched'?'good':'warn'}>{b?.reason||'多模型明细缺失或版本不支持。'}{valid&&<div>用量：{String(m.status||'—')} · 结算：{String(m.settlement_status||'—')}</div>}</Notice>
  {valid&&<>
   <div className="ld-table-wrap"><table className="ld-bill-table"><thead><tr><th>模型 / 用途</th>{fields.map(([label])=><th key={label}>{label}</th>)}<th>记录额度</th></tr></thead><tbody>{m.items.map((it:Obj,i:number)=><tr key={String(it.item_id||i)}><td>{it.type==='advisor'?'Advisor':it.type==='executor'?'执行模型':'其他工具费用'}<small>{String(it.model||'')} {present(it.iteration_index)?'#'+num(it.iteration_index,0):''}</small><small>{String(it.pricing_status||'')}</small></td>{fields.map(([,key])=><td key={key}>{num(it[key],0)}</td>)}<td>{money(it.quota)}<small>{num(it.quota,0)} quota</small></td></tr>)}</tbody></table></div>
   {m.items.filter((it:Obj)=>it.pricing).map((it:Obj,i:number)=><details key={String(it.item_id||i)}><summary>{String(it.model||it.type)} · 历史计费参数</summary><Fields items={[{label:'计费模式',value:it.billing_mode},{label:'固定单价 USD / 次',value:it.billing_mode==='fixed'?it.pricing.model_price:undefined},{label:'命中档位',value:it.matched_tier},...ratios.filter(([,key])=>it.billing_mode==='ratio'||key==='group_ratio').map(([label,key])=>({label,value:present(it.pricing[key])?ratio(it.pricing[key]):undefined})),{label:'动态输入倍率',value:ratio(it.dynamic_pricing?.input_ratio)},{label:'动态输出倍率',value:ratio(it.dynamic_pricing?.output_ratio)}]}/>{it.billing_mode==='tiered_expr'&&it.pricing.expression&&<pre className="ld-expression-code">{String(it.pricing.expression)}</pre>}</details>)}
   <div className="ld-formula"><div className="ld-formula-caption">记录额度合计（不再次扣费）</div><div>执行 {num(m.executor_quota,0)} + Advisor {num(m.advisor_quota,0)} + 其他 {num(m.other_quota,0)} + 取整 {num(m.rounding_adjustment_quota,0)} = <strong>{num(m.total_quota,0)} quota</strong></div></div>
   <p className="ld-footnote">一条客户端请求；顾问调用独立展示。未知分项不视为零用量；以上金额以服务端历史记录为准。</p>
  </>}
 </Section>
}
function BillingPanel({b,d,demo}:{b?:Billing;d:Obj;demo:boolean}){
 if(!b)return <Notice kind="warn">当前后端未返回费用解释数据，请更新服务版本。实际额度仍以日志记录为准。</Notice>
 const c={Rate:b.currency_rate,QuotaPerUnit:b.quota_per_unit}
 const money=(value:unknown)=>usdCny(value,c)
 const computed=present(b.recomputed_usd)&&b.lines?.length>0
 const tokens=b.mode==='ratio'
 const source=b.funding_source==='subscription'?'订阅额度':b.funding_source==='wallet'?'钱包余额':b.funding_source||'未记录'
 const chips:[string,any][]=[['模型倍率',b.model_ratio],['输出倍率',b.completion_ratio],['缓存读取倍率',b.cache_ratio],['缓存创建倍率',b.cache_creation_ratio],['5 分钟创建倍率',d.cache_creation_ratio_5m],['1 小时创建倍率',d.cache_creation_ratio_1h],['生效倍率',b.group_ratio]]
 const terms=(b.lines||[]).filter(line=>line.quantity>0&&present(line.unit_price_usd))
 return <>
  <div className="ld-billing-hero">
   <div className="ld-billing-top"><div><div className="ld-billing-label">{b.funding_source==='subscription'?'日志记录费用 · 订阅计费等价':'日志记录费用'}</div><div className="ld-amount ld-num" data-testid="recorded-cost">{money(b.recorded_usd)}</div><div className="ld-muted">{num(b.recorded_quota,0)} quota · 实际记录额度</div></div>
    <div className="ld-billing-summary"><div><span>记录原价金额</span><strong>{quotaCny(b.recorded_original_quota,c)}</strong><small>现有排行统计口径</small></div><div><span>生效倍率</span><strong>{ratio(b.group_ratio)}</strong><small>{b.group_source==='user'?'用户专属倍率':b.group_source==='group'?'分组倍率':'未记录'}</small></div></div></div>
   <div className="ld-billing-foot"><Glyph name="info" size={15}/><span>按系统配置 {num(b.quota_per_unit,0)} quota / USD 换算 · 1 USD = {num(b.currency_rate,6)} CNY · 扣费来源：{source}</span></div>
  </div>
  <Section title="费用计算明细" icon="bill" meta={modes[b.mode]||b.mode}>
   {b.mode==='ratio'&&<div className="ld-price-chips">{chips.filter(([,v])=>present(v)).map(([name,v])=><span key={name}>{name} <b>{ratio(v)}</b></span>)}</div>}
   {b.mode==='per_call'&&<div className="ld-price-chips"><span>模型按次单价 <b>{money(b.model_price)}</b></span><span>生效倍率 <b>{ratio(b.group_ratio)}</b></span></div>}
   {b.mode==='tiered'&&<div className="ld-tier"><Fields items={[{label:'命中档位',value:b.matched_tier,always:true},{label:'生效倍率',value:ratio(b.group_ratio),always:true}]}/>{b.expression&&<><div className="ld-small-heading">日志中的计费表达式（仅展示，不执行）</div><pre className="ld-expression-code">{b.expression}</pre></>}</div>}
   {computed&&<>
    <div className="ld-table-wrap"><table className="ld-bill-table"><thead><tr><th>计费项目</th><th>{tokens?'计费 Token':'数量'}</th><th>{tokens?'单价 / 百万 Token':'单价 / 次'}</th><th>重算金额（人民币）</th></tr></thead><tbody>
      {b.lines.map(line=><tr key={line.key}><td>{line.label}{line.key==='input'&&b.usage_semantic==='inclusive'&&present(b.prompt_tokens)&&<small>{num(b.prompt_tokens,0)} − {num(b.cache_read,0)}{Number(b.cache_write)>0?' − '+num(b.cache_write,0):''}</small>}{line.key==='input'&&b.usage_semantic==='anthropic'&&<small>Anthropic 输入不含缓存</small>}</td><td>{num(line.quantity,0)}</td><td>{money(line.unit_price_usd)}</td><td>{money(line.usd)}</td></tr>)}
      <tr className="ld-sum-row"><td colSpan={3}>按日志参数重算{b.status==='partial'?'基础费用':'合计'}</td><td>{money(b.recomputed_usd)}</td></tr>
    </tbody></table></div>
    <div className="ld-formula" data-testid="billing-formula"><div className="ld-formula-caption">计算公式</div>
      {tokens?<div className="ld-formula-text">({terms.length?terms.map(l=>num(l.quantity,0)+' × '+money(l.unit_price_usd)).join(' + '):'0'}) ÷ 1,000,000 × {num(b.group_ratio,6)}</div>:<div className="ld-formula-text">{num(b.lines[0]?.quantity,0)} 次 × {money(b.model_price)} × {num(b.group_ratio,6)}</div>}
      <div className="ld-formula-text">= <strong>{money(b.recomputed_usd)}</strong></div>
      <div className="ld-formula-text ld-formula-secondary">倍率前基础原价：{money(b.original_usd)}　·　理论额度（原始单位）：{num(b.recomputed_quota,6)} quota</div>
    </div>
   </>}
   {b.status==='matched'?<Notice kind="good"><strong>基础公式与记录额度一致（取整容差内）</strong><div>{b.reason}</div></Notice>:b.status==='different'?<Notice kind="warn"><strong>{demo?'演示记录与基础公式重算不同':'记录额度与基础公式重算不同'}</strong><div>记录 {money(b.recorded_usd)} · 重算 {money(b.recomputed_usd)} · 差额（重算 − 记录） {quotaCny(b.difference_quota,c)}。</div><div>{b.reason}</div></Notice>:<Notice kind="info"><strong>{b.status==='partial'?'仅展示可核实的基础费用':'无法完整重算结算金额'}</strong><div>{b.reason}</div></Notice>}
   {b.mode==='ratio'&&b.status!=='unavailable'&&<p className="ld-footnote">基础单价使用现有日志导出的模型倍率 × 2 USD / 百万 Token 口径。金额以日志实际记录为准；历史附加结算信息可能不完整。</p>}
   {b.funding_source==='subscription'&&<div className="ld-subscription"><div className="ld-small-heading">订阅扣费记录</div><Fields items={[{label:'套餐',value:d.subscription_plan_title},{label:'套餐 ID',value:d.subscription_plan_id},{label:'订阅 ID',value:d.subscription_id},{label:'订阅总额度',value:present(d.subscription_total)?quotaCny(d.subscription_total,c):undefined},{label:'已使用额度',value:present(d.subscription_used)?quotaCny(d.subscription_used,c):undefined},{label:'剩余额度',value:present(d.subscription_remain)?quotaCny(d.subscription_remain,c):undefined},{label:'本次订阅消耗',value:quotaCny(d.subscription_consumed,c)},{label:'预扣额度',value:quotaCny(d.subscription_pre_consumed,c)},{label:'结算差额',value:quotaCny(d.subscription_post_delta,c)},{label:'钱包扣费额度',value:quotaCny(d.wallet_quota_deducted,c)}]}/><p className="ld-footnote">记录金额为额度等价，不代表本次另行收取现金。</p></div>}
  </Section>
 </>
}
function TokenUsage({row,b,d}:{row:Obj;b?:Billing;d:Obj}){
 const input=b?.total_input,uncached=b?.uncached_input,read=b?.cache_read,write=b?.cache_write
 const total=numeric(input),cached=numeric(read),created=numeric(write)??0,plain=numeric(uncached)
 const bar=total!==undefined&&total>0&&cached!==undefined&&plain!==undefined&&Math.abs(plain+cached+created-total)<0.001
 const hit=bar?100*cached!/total!:undefined
 return <Section title="Token 用量" icon="usage" meta={bar?'输入缓存命中率 '+hit!.toFixed(1)+'%':undefined}>
  <div className="ld-usage-metrics"><div><span>{present(input)?'总输入 Token':'日志输入 Token'}</span><strong>{num(input??row.prompt_tokens,0)}</strong></div><div><span>输出 Token</span><strong>{num(b?.completion_tokens??row.completion_tokens,0)}</strong></div><div><span>缓存命中</span><strong className="ld-accent">{num(read,0)}</strong></div></div>
  {bar&&<div className="ld-usage-bar" role="img" aria-label={'输入缓存命中率 '+hit!.toFixed(1)+'%'}><span className="ld-bar-input" style={{width:(100*plain!/total!)+'%'}}/><span className="ld-bar-read" style={{width:(100*cached!/total!)+'%'}}/>{created>0&&<span className="ld-bar-write" style={{width:(100*created/total!)+'%'}}/>}</div>}
  <div className="ld-usage-legend"><span><i className="ld-bar-input"/>非缓存输入 {num(uncached,0)}</span><span><i className="ld-bar-read"/>缓存读取 {num(read,0)}</span><span><i className="ld-bar-write"/>缓存创建 {num(write,0)}</span>{present(d.cache_creation_tokens_5m)&&<span>5m {num(d.cache_creation_tokens_5m,0)}</span>}{present(d.cache_creation_tokens_1h)&&<span>1h {num(d.cache_creation_tokens_1h,0)}</span>}</div>
  <p className="ld-footnote">{b?.usage_semantic==='anthropic'?'Anthropic 输入字段不含缓存；总输入按独立缓存用量合并。':bar?'输入字段已包含缓存，非缓存输入需扣除缓存读取与创建。':'缺少可靠的缓存或输入语义，暂不推算命中率。'}</p>
 </Section>
}
function Performance({row,d}:{row:Obj;d:Obj}){
 const use=numeric(row.use_time),first=numeric(row.frt_ms)
 const firstSeconds=first!==undefined&&first>0?first/1000:undefined
 const timeline=use!==undefined&&use>0&&firstSeconds!==undefined&&firstSeconds<=use
 return <div><Heading title="请求性能" icon="clock"/><div className="ld-timing"><div><span>总耗时</span><strong>{num(use,3)} <small>s</small></strong></div><div><span>首字延迟</span><strong className="ld-accent">{num(firstSeconds,3)} <small>s</small></strong></div></div>
 {timeline&&<><div className="ld-timing-track"><span style={{width:(100*firstSeconds!/use!)+'%'}}/></div><div className="ld-timing-labels"><span>开始</span><span>首字 {num(firstSeconds,3)}s</span><span>完成 {num(use,3)}s</span></div></>}
 <div className="ld-transport"><span className="ld-tag ld-tag-muted">{row.is_stream===true?'Stream':row.is_stream===false?'非流式':'流式状态未知'}</span>{row.stream_error===true&&<span className="ld-tag ld-tag-error">流异常</span>}{row.stream_error===false&&row.is_stream===true&&<span className="ld-muted">未记录流异常</span>}</div>{present(d.stream_end_reason)&&<div className="ld-footnote">结束原因：{String(d.stream_end_reason)}</div>}</div>
}
function Route({row,d}:{row:Obj;d:Obj}){
 const route=Array.isArray(d.route_channels)?d.route_channels.filter((v:any)=>Number.isInteger(Number(v))&&Number(v)>0):[]
 const nodes=[['请求模型',row.model_name],['实际模型',d.upstream_model_name],['使用分组',row.group_name],['计费渠道',named(row.channel_name,row.channel_id)]].filter(([,v])=>present(v))
 return <Section title="模型与渠道" icon="route">
  {nodes.length>0?<div className="ld-route">{nodes.map(([k,v],i)=><React.Fragment key={String(k)}>{i>0&&<span className="ld-route-arrow"><Glyph name="arrow" size={16}/></span>}<div className="ld-route-node"><span>{k}</span><b>{String(v)}</b></div></React.Fragment>)}</div>:<p className="ld-muted">日志未记录模型或渠道信息</p>}
  {route.length>0?<div className="ld-attempts"><span className="ld-muted">已记录渠道尝试链路</span><div>{route.map((id:any,i:number)=><React.Fragment key={i}>{i>0&&<span className="ld-route-arrow">→</span>}<span className={'ld-attempt '+(i===route.length-1?'ld-attempt-last':'')}>#{id}</span></React.Fragment>)}</div></div>:<p className="ld-footnote">当前日志未记录完整重试渠道链路。</p>}
 </Section>
}
export default function LogDetail({row,category,onCopy}:{row:Obj;category?:string;onCopy:(text:string)=>void}){
 const currency=useContext(CurrencyContext)
 const d=detailOf(row),cat=row.category||category||'common',type=Number(row.type),b=row.billing as Billing|undefined
 const common=cat==='common',consume=common&&type===2,error=common&&type===5,request=consume||error,demo=row.site==='demo'
 const title=common?(row.model_name||types[type]||'使用日志'):cat==='login'?(row.username||'登录审计'):cat==='drawing'?(row.mj_id||'绘图任务'):(row.task_id||'异步任务')
 const tag=common?(types[type]||'其他日志'):cat==='login'?'登录审计':row.status||categories[cat]
 const clientItems:Item[]=[
  {label:'客户端',value:d.client_name,copy:true},
  {label:'客户端版本',value:d.client_version,copy:true,mono:true},
  {label:'SDK 版本',value:d.sdk_version,copy:true,mono:true},
  {label:'User-Agent (UA)',value:d.user_agent,copy:true,mono:true,always:true},
 ]
 const requestItems:Item[]=[{label:'用户',value:named(row.username,row.user_id),always:true},{label:'令牌',value:named(row.token_name,row.token_id)},{label:'分组',value:row.group_name},{label:'Request ID',value:row.request_id,mono:true,copy:true,always:request},{label:'上游 Request ID',value:row.upstream_request_id,mono:true,copy:true,always:request},{label:'来源 IP',value:row.ip,mono:true,copy:true},{label:'请求路径',value:d.request_path,mono:true},{label:'请求方法',value:d.request_method},{label:'推理强度',value:d.reasoning_effort},...clientItems]
 const diagnostics:Item[]=[{label:'日志 ID',value:row.id,copy:true},{label:'源事件 ID',value:row.source_id,copy:true},{label:'来源站点',value:row.site},{label:'记录错误码',value:row.status_code},{label:'结算状态',value:d.billing_settlement_status},{label:'历史额度换算单位',value:d.reconciliation_quota_per_unit},{label:'错误类型',value:d.error_type},{label:'错误代码',value:d.error_code},{label:'拒绝阶段',value:d.stage},{label:'令牌部门 ID',value:d.token_dept_id},{label:'本地估算 Token',value:present(d.local_count_tokens)?(d.local_count_tokens?'是':'否'):undefined},{label:'多密钥渠道',value:present(d.is_multi_key)?(d.is_multi_key?'是':'否'):undefined},{label:'密钥序号',value:d.multi_key_index},{label:'用量回填',value:d.usage_backfill_status},{label:'流结束原因',value:d.stream_end_reason},{label:'流异常次数',value:d.stream_error_count},{label:'记录更新时间',value:Number(row.updated_at)>0?date(row.updated_at):undefined}]
 return <article className="log-detail" data-testid="request-inspector" data-category={cat}>
  <header className="ld-intro"><div><div className="ld-eyebrow">{request?'REQUEST INSPECTOR':'LOG INSPECTOR'} / #{row.id??'—'}</div><div className="ld-title-line"><h2>{title}</h2><span className={'ld-tag '+(error?'ld-tag-error':consume?'ld-tag-good':'ld-tag-muted')}>{tag}</span></div><div className="ld-intro-meta"><span>{date(row.created_at||row.submit_time)}</span><span className="ld-dot"/><span>{categories[cat]||cat}</span>{request&&row.is_stream===true&&<><span className="ld-dot"/><span>流式请求</span></>}</div></div>{demo&&<span className="ld-demo">演示日志</span>}</header>
  {consume&&(Object.prototype.hasOwnProperty.call(d,'multi_model_billing')?<MultiModelPanel b={b} d={d} row={row}/>:<BillingPanel b={b} d={d} demo={demo}/>)}
  {error&&<div className="ld-error-hero"><span className="ld-icon"><Glyph name="alert" size={23}/></span><div><div className="ld-muted">请求异常 · {present(row.status_code)?'HTTP '+row.status_code:'错误码未记录'}</div><h3>{d.error_code||d.error_type||d.stream_end_reason||'请求错误记录'}</h3>{(d.error_type||d.stage)&&<p>{[d.error_type,d.stage].filter(Boolean).join(' · ')}</p>}<p>{d.content||d.fail_reason||'错误原文未记录或未开启日志文本同步。'}</p></div></div>}
  {common&&!request&&<div className="ld-ledger"><div className="ld-small-heading">账务 / 系统记录</div><strong>{quotaCny(row.quota,currency)}</strong><p>{d.content||'此类记录不适用消费 Token 计费公式。'}</p></div>}
  {request&&<TokenUsage row={row} b={b} d={d}/>}
  {request&&<div className="ld-section ld-split"><div><Heading title="请求信息" icon="user"/><Fields items={requestItems} onCopy={onCopy}/></div><Performance row={row} d={d}/></div>}
  {request&&<Route row={row} d={d}/>}
  {request&&Array.isArray(d.request_conversion)&&d.request_conversion.length>0&&<Section title="请求协议转换" icon="route"><div className="ld-route">{d.request_conversion.map((v:any,i:number)=><React.Fragment key={i}>{i>0&&<span className="ld-route-arrow">→</span>}<div className="ld-route-node"><b>{String(v)}</b></div></React.Fragment>)}</div></Section>}
  {request&&present(d.usage_backfill_status)&&<Section title="用量回查与结算" icon="activity" meta={String(d.usage_backfill_status)}><Fields items={[{label:'回查状态',value:d.usage_backfill_status},{label:'原因',value:d.usage_backfill_reason},{label:'来源',value:d.usage_backfill_source},{label:'尝试次数',value:d.usage_backfill_attempts},{label:'耗时 (ms)',value:d.usage_backfill_elapsed_ms},{label:'检查时间',value:present(d.usage_backfill_checked_at)?date(d.usage_backfill_checked_at):undefined},{label:'上游流状态',value:d.usage_backfill_upstream_stream_status},{label:'上游流结束原因',value:d.usage_backfill_upstream_stream_end_reason},{label:'结算状态',value:d.billing_settlement_status}]}/>{d.usage_backfill_status==='warning'&&<Notice kind="warn">上游用量回查存在警告，不能视为已核准的用量。</Notice>}</Section>}
  {request&&(present(d.usage_reconciliation_new_quota)||present(d.usage_adjustment_new_quota))&&<Section title="历史账单修正" icon="bill"><Fields items={[{label:'修正方式',value:present(d.usage_adjustment_new_quota)?'人工调账':'用量回查重算'},{label:'原额度 (quota)',value:d.usage_adjustment_old_quota??d.usage_reconciliation_old_quota},{label:'修正后额度 (quota)',value:d.usage_adjustment_new_quota??d.usage_reconciliation_new_quota},{label:'差额 (quota)',value:d.usage_reconciliation_delta??(present(d.usage_adjustment_old_quota)&&present(d.usage_adjustment_new_quota)?Number(d.usage_adjustment_new_quota)-Number(d.usage_adjustment_old_quota):undefined)},{label:'操作时间',value:date(d.usage_adjustment_applied_at??d.usage_reconciliation_applied_at)},{label:'操作人 ID',value:d.usage_adjustment_operator_id??d.usage_reconciliation_operator_id}]}/><p className="ld-footnote">以上来自主站日志审计字段，仅供核对；分析站不执行调账。</p></Section>}
  {request&&(d.audio||d.ws||present(d.audio_input)||present(d.audio_output))&&<Section title="音频与实时用量" icon="usage"><Fields items={[{label:'音频输入 Token',value:d.audio_input},{label:'音频输出 Token',value:d.audio_output},{label:'文本输入 Token',value:d.text_input},{label:'文本输出 Token',value:d.text_output},{label:'音频输入倍率',value:d.audio_ratio},{label:'音频输出倍率',value:d.audio_completion_ratio}]}/></Section>}
  {d.other_metadata_unavailable&&<Notice kind="warn">源 other 元数据过长或 JSON 无法解析，结构化详情可能不完整。</Notice>}
  {cat==='login'&&<Section title="登录与安全审计" icon="shield"><Fields onCopy={onCopy} items={[{label:'用户',value:named(row.username,row.user_id),always:true},{label:'登录方式',value:row.login_method,always:true},{label:'登录时间',value:date(row.created_at)},{label:'来源 IP',value:row.ip,mono:true,copy:true},...clientItems,{label:'审计内容',value:d.content}]}/></Section>}
  {(cat==='drawing'||cat==='task')&&<><Section title="任务执行信息" icon="activity"><Fields onCopy={onCopy} items={[{label:cat==='drawing'?'绘图 ID':'任务 ID',value:cat==='drawing'?row.mj_id:row.task_id,copy:true,mono:true,always:true},{label:'状态',value:row.status,always:true},{label:'执行进度',value:d.progress},{label:'平台',value:row.platform},{label:'操作',value:row.action},{label:'用户',value:named(row.username,row.user_id)},{label:'模型',value:d.origin_model_name},{label:'上游模型',value:d.upstream_model_name},{label:'渠道',value:named(row.channel_name,row.channel_id)},{label:'提交时间',value:date(row.submit_time)},{label:'记录金额',value:present(row.quota)?quotaCny(row.quota,currency):undefined},{label:'失败原因',value:d.fail_reason}]}/></Section>{(present(d.prompt)||present(d.description)||d.image_url_available||d.video_url_available)&&<Section title="任务内容" icon="info"><Fields items={[{label:'提示词',value:d.prompt},{label:'描述',value:d.description},{label:'图片',value:d.image_url_available?'源日志记录了图片链接（未同步实际链接）':undefined},{label:'视频',value:d.video_url_available?'源日志记录了视频链接（未同步实际链接）':undefined}]}/></Section>}</>}
  {common&&!request&&<Section title="记录信息" icon="user"><Fields items={requestItems} onCopy={onCopy}/></Section>}
  {consume&&present(d.content)&&<Section title="日志内容" icon="info"><p className="ld-text">{String(d.content)}</p></Section>}
  <div className="ld-diagnostics"><details><summary>技术诊断与日志标识</summary><div className="ld-details-body"><Fields items={diagnostics} onCopy={onCopy}/>{demo&&present(row.status_code)&&<p className="ld-footnote">演示错误码为独立生成字段，不代表本条消费请求实际失败。</p>}</div></details><details><summary>查看结构化原始字段（脱敏 JSON）</summary><div className="ld-details-body"><div className="ld-json-top"><span>仅展示同步字段白名单</span><button type="button" className="ld-button" onClick={()=>onCopy(JSON.stringify(d,null,2))}><Glyph name="copy" size={15}/> 复制 JSON</button></div><pre>{JSON.stringify(d,null,2)}</pre></div></details></div>
  <footer className="ld-footer"><span>ANALYTICS SITE · REQUEST DETAIL</span><span>Asia/Shanghai · 快照内记录</span></footer>
 </article>
}
