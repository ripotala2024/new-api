import React,{useContext} from 'react'
import {CurrencyContext,quotaCny} from './currency'
import {compactTokens,exactNumber,numeric,percentage} from './rank-format.mjs'
import './rank-table.css'
import {useNarrowLayout} from './useNarrowLayout'

type RankRow=Record<string,any>
type Props={
 rows:RankRow[]
 dimension:string
 offset?:number
 onCopy:(value:string)=>Promise<boolean>
 onDrilldown?:(row:RankRow)=>void
 empty?:React.ReactNode
}
type Tone='normal'|'muted'|'amount'|'input'|'output'|'cache'|'create'|'good'|'bad'|'timing'|'group'|'model'|'token'|'channel'
const dimensionLabel:Record<string,string>={user:'用户',token:'令牌',group:'分组',model:'模型',channel:'渠道','token-model':'模型','group-model':'模型','channel-model':'模型'}
const raw=(v:unknown)=>v===undefined||v===null?'':String(v)
const present=(v:unknown)=>v!==undefined&&v!==null&&v!==''
const positive=(v:unknown)=>(numeric(v)??0)>0
const plainTone=(v:unknown,tone:Tone):Tone=>positive(v)?tone:'muted'

function CopyValue({field,label,value,original,tooltip,tone='normal',onCopy}:{field:string;label:string;value:string;original:string;tooltip?:string;tone?:Tone;onCopy:Props['onCopy']}){
 if(value==='—'||!value||!original)return <span className="rt-missing" data-field={field}>—</span>
 return <button type="button" className={'rt-value rt-'+tone} data-field={field} data-testid={'rank-copy-'+field}
  title={tooltip??label+'：'+original+'（点击复制）'} aria-label={'复制'+label+'：'+original}
  onClick={()=>void onCopy(original)}>{value}</button>
}
function MetricLine({label,children}:{label:string;children:React.ReactNode}){
 return <div className="rt-line"><span className="rt-label">{label}</span>{children}</div>
}

export default function RankTable({rows,dimension,offset=0,onCopy,onDrilldown,empty}:Props){
 const currency=useContext(CurrencyContext)
 const narrow=useNarrowLayout()
 const label=dimensionLabel[dimension]||'排行对象'
 if(!rows.length)return <>{empty??null}</>
 function field(row:RankRow,key:string,label:string,value:string,tone:Tone='normal',original=raw(row[key]),tooltip?:string){
  return <CopyValue field={key} label={label} value={value} original={original} tooltip={tooltip} tone={tone} onCopy={onCopy}/>
 }
 function name(row:RankRow,key:string,caption:string,tone:Tone='normal'){
  return field(row,key,caption,raw(row[key])||'—',tone)
 }
 function id(row:RankRow,key:string,caption:string){
  return present(row[key])?field(row,key,caption,'#'+raw(row[key]),'muted'):null
 }
 function count(row:RankRow,key:string,caption:string,tone:Tone='normal'){
  return field(row,key,caption,exactNumber(row[key]),tone)
 }
 function token(row:RankRow,key:string,caption:string,tone:Tone){
  return field(row,key,caption,compactTokens(row[key]),plainTone(row[key],tone),raw(row[key]),caption+'：'+exactNumber(row[key])+' Token（点击复制原始值）')
 }
 function money(row:RankRow,key:string,caption:string,tone:Tone){
  const v=quotaCny(row[key],currency)
  return field(row,key,caption,v,tone,v,caption+'：'+v+'（点击复制人民币金额）')
 }
 function identity(row:RankRow){
  switch(dimension){
   case 'user':return <><div className="rt-identity-main">{name(row,'username','用户')}</div>{id(row,'user_id','用户 ID')}</>
   case 'token':return <><div className="rt-identity-main">{name(row,'token_name','令牌','token')}</div><div className="rt-identity-meta">{name(row,'username','用户','muted')}{id(row,'token_id','令牌 ID')}</div><div>{name(row,'group_name','分组','group')}</div></>
   case 'channel':return <><div className="rt-identity-main">{name(row,'channel_name','渠道','channel')}</div>{id(row,'channel_id','渠道 ID')}</>
   case 'group':return name(row,'group_name','分组','group')
   case 'model':case 'token-model':case 'group-model':case 'channel-model':return name(row,'model_name','模型','model')
   default:return <span className="rt-missing">—</span>
  }
 }
 if(narrow)return <div className="rt-mobile-list" data-testid="rank-mobile-list" data-dimension={dimension} aria-label={label+'排行'}>
  {rows.map((row,index)=>{
   const position=offset+index+1,rate=percentage(row.error_rate),latency=numeric(row.avg_use_time)
   return <article key={position} className="rt-mobile-card" data-testid="rank-mobile-row">
    <div className="rt-mobile-heading">
     <div className="rt-identity-layout"><span className={'rt-position'+(position<=3?' rt-top-'+position:'')} data-testid="rank-position">{position}</span><div className="rt-identity-content">{identity(row)}</div></div>
     <div className="rt-mobile-cost"><span className="rt-label">消耗 · 人民币</span>{money(row,'quota','消耗金额','amount')}<MetricLine label="原价">{money(row,'original_quota','原价金额','muted')}</MetricLine></div>
    </div>
    <div className="rt-mobile-quality">
     <div><span className="rt-label">请求</span>{count(row,'request_count','请求数')}</div>
     <div><span className="rt-label">失败</span>{count(row,'error_count','失败请求',plainTone(row.error_count,'bad'))}</div>
     <div><span className="rt-label">错误率</span>{field(row,'error_rate','错误率',rate,plainTone(row.error_rate,'bad'),raw(row.error_rate),'错误率：'+rate+'（原始比率 '+raw(row.error_rate)+'，点击复制）')}</div>
    </div>
    <div className="rt-mobile-usage">
     <MetricLine label="输入">{token(row,'prompt_tokens','输入 Token','input')}</MetricLine>
     <MetricLine label="输出">{token(row,'completion_tokens','输出 Token','output')}</MetricLine>
     <MetricLine label="缓存命中">{token(row,'cache_tokens','缓存命中 Token','cache')}</MetricLine>
     <MetricLine label="缓存创建">{token(row,'cache_creation_tokens','缓存创建 Token','create')}</MetricLine>
    </div>
    <div className="rt-mobile-footer">
     <MetricLine label="命中率">{row.cache_hit_rate==null?<span className="rt-missing">—</span>:field(row,'cache_hit_rate','综合缓存命中率',percentage(row.cache_hit_rate),'cache')}</MetricLine>
     <MetricLine label="均耗时">{field(row,'avg_use_time','平均用时',latency===undefined?'—':exactNumber(latency)+' s','timing')}</MetricLine>
    </div>
    <div className="rt-mobile-actions">
     <details className="rt-mobile-more"><summary>更多指标</summary><div className="rt-mobile-usage">
      <MetricLine label="重试成功">{count(row,'retry_success_count','重试成功次数',plainTone(row.retry_success_count,'good'))}</MetricLine>
      <MetricLine label="重试失败">{count(row,'retry_failed_count','重试失败次数',plainTone(row.retry_failed_count,'bad'))}</MetricLine>
      <MetricLine label="直接错误">{count(row,'direct_error_count','直接错误次数',plainTone(row.direct_error_count,'bad'))}</MetricLine>
      {row.openai_cache_hit_rate!=null&&<MetricLine label="OpenAI">{field(row,'openai_cache_hit_rate','OpenAI 缓存命中率',percentage(row.openai_cache_hit_rate),'cache')}</MetricLine>}
      {row.anthropic_cache_hit_rate!=null&&<MetricLine label="Claude">{field(row,'anthropic_cache_hit_rate','Claude 缓存命中率',percentage(row.anthropic_cache_hit_rate),'cache')}</MetricLine>}
     </div></details>
     {onDrilldown&&<button type="button" className="rt-drill" disabled={dimension==='token'?!positive(row.token_id):dimension==='channel'?!positive(row.channel_id):false} onClick={()=>onDrilldown(row)}>模型明细 <span aria-hidden="true">›</span></button>}
    </div>
   </article>
  })}
 </div>
 return <>
  <div className="rt-hint"><span>按消耗金额降序</span><span className="rt-hint-separator">·</span><span>Token 使用十进制 K / M / B / T 缩写，悬停查看完整值，点击复制</span></div>
  <div className="rt-scroll scrollbar" data-testid="rank-table-scroll">
   <table className="rt-table" data-testid="rank-table" data-dimension={dimension} aria-label={label+'排行'}>
    <thead><tr>
     <th scope="col" className="rt-identity"><span className="rt-head-title">{label}</span><small>名次 / 标识</small></th>
     <th scope="col" className="rt-cost-col"><span className="rt-head-title">费用</span><small>人民币 · 降序</small></th>
     <th scope="col" className="rt-quality-col"><span className="rt-head-title">请求质量</span><small>请求 / 失败 / 错误率</small></th>
     <th scope="col" className="rt-usage-col"><span className="rt-head-title">Token 用量</span><small>输入 / 输出</small></th>
     <th scope="col" className="rt-cache-col"><span className="rt-head-title">缓存用量</span><small>命中 / 创建</small></th>
     <th scope="col" className="rt-time-col"><span className="rt-head-title">性能</span><small>平均用时</small></th>
     <th scope="col" className="rt-retry-col"><span className="rt-head-title">错误与重试</span><small>成功 / 失败 / 直接错误</small></th>
     {onDrilldown&&<th scope="col" className="rt-action">操作</th>}
    </tr></thead>
    <tbody>{rows.map((row,index)=>{
     const position=offset+index+1
     const rate=percentage(row.error_rate)
     const latency=numeric(row.avg_use_time)
     return <tr key={position} data-testid="rank-row">
      <td className="rt-identity"><div className="rt-identity-layout"><span className={'rt-position'+(position<=3?' rt-top-'+position:'')} data-testid="rank-position">{position}</span><div className="rt-identity-content">{identity(row)}</div></div></td>
      <td className="rt-cost-col"><div className="rt-stack">
       <MetricLine label="消耗">{money(row,'quota','消耗金额','amount')}</MetricLine>
       <MetricLine label="原价">{money(row,'original_quota','原价金额','muted')}</MetricLine>
      </div></td>
      <td className="rt-quality-col"><div className="rt-stack">
       <MetricLine label="请求">{count(row,'request_count','请求数')}</MetricLine>
       <MetricLine label="失败">{count(row,'error_count','失败请求',plainTone(row.error_count,'bad'))}</MetricLine>
       <MetricLine label="错误率">{field(row,'error_rate','错误率',rate,plainTone(row.error_rate,'bad'),raw(row.error_rate),'错误率：'+rate+'（原始比率 '+raw(row.error_rate)+'，点击复制）')}</MetricLine>
      </div></td>
      <td className="rt-usage-col"><div className="rt-stack">
       <MetricLine label="输入">{token(row,'prompt_tokens','输入 Token','input')}</MetricLine>
       <MetricLine label="输出">{token(row,'completion_tokens','输出 Token','output')}</MetricLine>
      </div></td>
      <td className="rt-cache-col"><div className="rt-stack">
       <MetricLine label="命中">{token(row,'cache_tokens','缓存命中 Token','cache')}</MetricLine>
       <MetricLine label="创建">{token(row,'cache_creation_tokens','缓存创建 Token','create')}</MetricLine>
       <MetricLine label="命中率">{row.cache_hit_rate==null?<span className="rt-missing" title={Number(row.cache_usage_unknown_rows)>0?'存在无法确认语义的日志':'无已确认输入'}>—</span>:field(row,'cache_hit_rate','综合缓存命中率',percentage(row.cache_hit_rate),'cache')}</MetricLine>
       {row.openai_cache_hit_rate!=null&&<MetricLine label="OpenAI">{field(row,'openai_cache_hit_rate','OpenAI 缓存命中率',percentage(row.openai_cache_hit_rate),'cache')}</MetricLine>}
       {row.anthropic_cache_hit_rate!=null&&<MetricLine label="Claude">{field(row,'anthropic_cache_hit_rate','Claude 缓存命中率',percentage(row.anthropic_cache_hit_rate),'cache')}</MetricLine>}
      </div></td>
      <td className="rt-time-col">{field(row,'avg_use_time','平均用时',latency===undefined?'—':exactNumber(latency)+' s','timing')}</td>
      <td className="rt-retry-col"><div className="rt-stack">
       <MetricLine label="重试成功">{count(row,'retry_success_count','重试成功次数',plainTone(row.retry_success_count,'good'))}</MetricLine>
       <MetricLine label="重试失败">{count(row,'retry_failed_count','重试失败次数',plainTone(row.retry_failed_count,'bad'))}</MetricLine>
       <MetricLine label="直接错误">{count(row,'direct_error_count','直接错误次数',plainTone(row.direct_error_count,'bad'))}</MetricLine>
      </div></td>
      {onDrilldown&&<td className="rt-action"><button type="button" className="rt-drill" disabled={dimension==='token'?!positive(row.token_id):dimension==='channel'?!positive(row.channel_id):false} onClick={()=>onDrilldown(row)}>模型明细 <span aria-hidden="true">›</span></button></td>}
     </tr>
    })}</tbody>
   </table>
  </div>
 </>
}
