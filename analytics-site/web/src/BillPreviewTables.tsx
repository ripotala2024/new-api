import {Fragment,useId,useRef,useState} from 'react'
import {quotaCny} from './currency'
import {compactTokens,exactNumber} from './rank-format.mjs'
import {useNarrowLayout} from './useNarrowLayout'

type Numeric=number|string|null

type Amounts={rows?:Numeric;consume?:Numeric;refund?:Numeric;net?:Numeric}
type Model=Amounts&{name?:string;group?:string;prompt_tokens?:Numeric;completion_tokens?:Numeric;cache_tokens?:Numeric;cache_creation_tokens?:Numeric}
type Group=Amounts&{name?:string;models?:Model[]}
type Token=Group&{user_id?:Numeric;token_id?:Numeric;groups?:Group[]}
type Preview={currency?:{Rate?:number;QuotaPerUnit?:number};groups?:Group[];tokens?:Token[]}

const tabs=[{key:'group',label:'按分组'},{key:'token',label:'按令牌'}] as const
const tokenFields=[['输入','prompt_tokens'],['输出','completion_tokens'],['缓存读取','cache_tokens'],['缓存创建','cache_creation_tokens']] as const

export default function BillPreviewTables({preview}:{preview:Preview}){
 const id=useId(),tabButtons=useRef<(HTMLButtonElement|null)[]>([])
 const [tab,setTab]=useState(0),[expanded,setExpanded]=useState<Record<string,boolean>>({})
 const narrow=useNarrowLayout()
 const currency=preview.currency
 const canConvert=currency&&Number.isFinite(currency.Rate)&&Number.isFinite(currency.QuotaPerUnit)&&Number(currency.Rate)>0&&Number(currency.QuotaPerUnit)>0
 const totals=(row:Amounts)=><>{(['consume','refund','net'] as const).map(key=><td key={key} className={'text-right whitespace-nowrap '+(key==='net'?'bg-slate-100/80 font-semibold text-ink':'text-slate-700')} title={row[key]==null?undefined:`原始 quota：${exactNumber(row[key])}`}>
  {canConvert?quotaCny(row[key],currency):'—'}
 </td>)}</>

 const mobileAmounts=(row:Amounts)=><dl className="bill-mobile-amounts">
  <div className="bill-mobile-net"><dt>净消费（人民币）</dt><dd>{canConvert?quotaCny(row.net,currency):'—'}</dd></div>
  {([['consume','消费'],['refund','退款']] as const).map(([field,label])=><div key={field}><dt>{label}</dt><dd title={row[field]==null?undefined:'原始 quota：'+exactNumber(row[field])}>{canConvert?quotaCny(row[field],currency):'—'}</dd></div>)}
 </dl>
 return <div className="rounded-lg border border-line bg-white">
  <div role="tablist" aria-label="账单预览统计维度" className="flex flex-wrap gap-1 border-b border-line bg-slate-50 px-3 pt-2">
   {tabs.map(({key,label},index)=><button key={key} ref={node=>{tabButtons.current[index]=node}} type="button" role="tab" id={`${id}-${key}-tab`} aria-selected={tab===index} aria-controls={`${id}-${key}-panel`} tabIndex={tab===index?0:-1}
    onClick={()=>setTab(index)} onKeyDown={event=>{let next:number;if(event.key==='Home')next=0;else if(event.key==='End')next=tabs.length-1;else if(event.key==='ArrowLeft'||event.key==='ArrowRight')next=(index+(event.key==='ArrowLeft'?tabs.length-1:1))%tabs.length;else return;event.preventDefault();setTab(next);tabButtons.current[next]?.focus()}}
    className={'rounded-t-md border-b-2 px-4 py-2.5 text-sm font-medium focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent '+(tab===index?'border-accent bg-white text-accent':'border-transparent text-muted hover:text-ink')}>
    {label} <span className="ml-1 rounded bg-slate-100 px-1.5 py-0.5 text-xs text-slate-600">{exactNumber((key==='group'?preview.groups:preview.tokens)?.length??0)}</span>
   </button>)}
  </div>
  {tabs.map(({key,label},index)=>{
   const rows:Token[]=(key==='group'?preview.groups:preview.tokens)??[]
   return <div key={key} id={`${id}-${key}-panel`} role="tabpanel" aria-labelledby={`${id}-${key}-tab`} hidden={tab!==index}>
    {tab===index&&(rows.length===0?<p className="p-5 text-center text-sm text-muted">{key==='group'?'暂无分组数据':'暂无令牌数据'}</p>:narrow?<div data-testid="bill-preview-mobile" className="bill-mobile-list">
     {rows.map(row=>{
      const rowKey=key==='group'?JSON.stringify([key,row.name]):JSON.stringify([key,row.user_id,row.token_id]);const models=row.models??[],open=!!expanded[rowKey]
      const name=row.name||(key==='group'?'未分组':'未关联令牌'),groups=row.groups?.map(group=>group.name||'未分组').join('、')||'—'
      return <article key={rowKey} className="bill-mobile-row">
       <div className="bill-mobile-heading"><strong>{name}</strong><span>{exactNumber(row.rows)} 行</span></div>
       {key==='token'&&<p className="bill-mobile-meta">令牌 ID {row.token_id??'—'} · 用户 ID {row.user_id??'—'}<br/>分组：{groups}</p>}
       {mobileAmounts(row)}
       {models.length>0&&<button type="button" aria-expanded={open} className="bill-mobile-expand" onClick={()=>setExpanded(previous=>({...previous,[rowKey]:!previous[rowKey]}))}>{open?'收起':'展开'} {models.length} 个模型 <span aria-hidden="true">{open?'▴':'▾'}</span></button>}
       {open&&<div className="bill-mobile-models">{models.map(model=><section className="bill-mobile-model" key={JSON.stringify([model.group,model.name])}>
        <div className="bill-mobile-heading"><strong>{model.name||'未记录模型'}</strong><span>{exactNumber(model.rows)} 行</span></div>
        {key==='token'&&<p className="bill-mobile-meta">{model.group||'未分组'}</p>}
        {mobileAmounts(model)}
        <dl className="bill-mobile-tokens">{tokenFields.map(([metric,field])=><div key={field}><dt>{metric}</dt><dd title={exactNumber(model[field])}>{compactTokens(model[field])}</dd></div>)}</dl>
       </section>)}</div>}
      </article>
     })}
    </div>:<div className="overflow-x-auto">
     <table aria-label={`${label}账单汇总`} className="min-w-[760px] tabular-nums">
      <thead className="bg-slate-50"><tr><th scope="col" className="min-w-[12rem]">{key==='group'?'分组 / 模型':'令牌 / 模型'}</th><th scope="col">{key==='group'?'层级':'归属分组'}</th><th scope="col" className="text-right">行数</th><th scope="col" className="min-w-[8rem]">Token 用量</th><th scope="col" className="text-right whitespace-nowrap">消费（人民币）</th><th scope="col" className="text-right whitespace-nowrap">退款（人民币）</th><th scope="col" className="bg-slate-100 text-right whitespace-nowrap font-semibold">净消费（人民币）</th></tr></thead>
      <tbody>{rows.map(row=>{
       const rowKey=key==='group'?JSON.stringify([key,row.name]):JSON.stringify([key,row.user_id,row.token_id]); const models=row.models??[];const open=!!expanded[rowKey]
       const name=row.name||(key==='group'?'未分组':'未关联令牌');const groups=row.groups?.map(group=>group.name||'未分组').join('、')||'—'
       return <Fragment key={rowKey}>
        <tr className="border-b border-line bg-slate-50/60">
         <th scope="row" className="text-left font-semibold text-ink">
          {models.length>0?<button type="button" aria-expanded={open} onClick={()=>setExpanded(previous=>({...previous,[rowKey]:!previous[rowKey]}))} className="flex items-center gap-2 rounded text-left hover:underline focus-visible:outline focus-visible:outline-2 focus-visible:outline-accent"><span aria-hidden="true" className="w-3 shrink-0 text-muted">{open?'▾':'▸'}</span><span className="break-all">{name}</span><span className="whitespace-nowrap text-xs font-normal text-muted">{models.length} 个模型</span></button>:name}
          {key==='token'&&<div className="mt-1 text-xs font-normal text-muted">令牌 ID {row.token_id??'—'} · 用户 ID {row.user_id??'—'}</div>}
         </th>
         <td className="min-w-[6rem] text-slate-700">{key==='group'?'分组汇总':groups}</td><td className="text-right whitespace-nowrap">{exactNumber(row.rows)}</td><td className="text-xs text-muted">{models.length?'展开查看':'—'}</td>{totals(row)}
        </tr>
        {open&&models.map(model=><tr key={JSON.stringify([model.group,model.name])} className="border-b border-line/60 hover:bg-slate-50/70">
         <th scope="row" className="break-all pl-8 text-left font-medium text-slate-700">{model.name||'未记录模型'}</th><td className="text-slate-700">{key==='group'?'模型汇总':(model.group||'未分组')}</td><td className="text-right whitespace-nowrap">{exactNumber(model.rows)}</td>
         <td><dl className="grid gap-1 text-xs">{tokenFields.map(([metric,field])=><div key={field} className="flex justify-between gap-2 whitespace-nowrap"><dt className="text-muted">{metric}</dt><dd className="font-medium text-slate-700" title={exactNumber(model[field])}>{compactTokens(model[field])}</dd></div>)}</dl></td>{totals(model)}
        </tr>)}
       </Fragment>
      })}</tbody>
     </table>
    </div>)}
   </div>
  })}
 </div>
}
