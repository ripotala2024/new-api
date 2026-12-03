import React, { useState } from 'react';
import { Button, Modal } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, convertUSDToCurrency, renderQuota } from '../../../../helpers';

const obj = v => v && typeof v === 'object' && !Array.isArray(v) ? v : undefined;
const integer = v => Number.isSafeInteger(v) && v >= 0 ? v : undefined;
const finite = v => typeof v === 'number' && Number.isFinite(v) ? v : undefined;
const str = v => typeof v === 'string' ? v : '';
export const hasMultiModelBilling = other => !!obj(other) && Object.prototype.hasOwnProperty.call(other, 'multi_model_billing');
export function readMultiModelBilling(other) {
  const b = obj(obj(other)?.multi_model_billing);
  if (!b || b.version !== 1 || !Array.isArray(b.items) || b.items.length > 128) return undefined;
  const calls = integer(b.advisor_calls), total = integer(b.total_quota), executor = integer(b.executor_quota), advisor = integer(b.advisor_quota), otherQuota = integer(b.other_quota), rounding = finite(b.rounding_adjustment_quota), unit = finite(b.quota_per_unit);
  if ([calls,total,executor,advisor,otherQuota,rounding,unit].some(v=>v===undefined) || !Number.isSafeInteger(rounding) || unit <= 0) return undefined;
  const ids = new Set();
  for (const item of b.items) {
    if (!obj(item) || !str(item.item_id) || ids.has(item.item_id) || !['executor','advisor','other'].includes(item.type) || (item.quota!=null && integer(item.quota)===undefined)) return undefined;
    ids.add(item.item_id);
  }
  const subtotal = type=>b.items.filter(i=>i.type===type).reduce((n,i)=>n+(integer(i.quota)??0),0);
  const consistent = b.items.filter(i=>i.type==='executor').length===1 && b.items.filter(i=>i.type==='advisor').length===calls && subtotal('executor')===executor && subtotal('advisor')===advisor && subtotal('other')===otherQuota && executor+advisor+otherQuota+rounding===total;
  return { calls,total,executor,advisor,otherQuota,rounding,unit,consistent,items:b.items,status:str(b.status),settlement:str(b.settlement_status),reasons:Array.isArray(b.reason_codes)?b.reason_codes.filter(v=>typeof v==='string'):[] };
}

function MultiModelReconcile({requestId}) {
  const {t}=useTranslation();
  const [busy,setBusy]=useState(false),[result,setResult]=useState(null),[failed,setFailed]=useState(false);
  const confirm=()=>Modal.confirm({
    title:t('Reconcile upstream usage'),
    content:t('Recalculate this request using its original prices. The confirmed difference may debit or refund the account. Repeated requests use the same settlement receipt.'),
    onOk:async()=>{
      if(busy)return;
      setBusy(true);setFailed(false);
      try {
        const {data}=await API.post('/api/log/usage_backfill/reconcile',{request_id:requestId});
        if(data?.success===true&&data.data)setResult(data.data);else setFailed(true);
      }catch{setFailed(true)}finally{setBusy(false)}
    }
  });
  const receipt=obj(result?.receipt);
  const original=readMultiModelBilling({multi_model_billing:result?.original_multi_model_billing}),corrected=readMultiModelBilling({multi_model_billing:result?.corrected_multi_model_billing});
  return <div style={{borderTop:'1px solid var(--semi-color-border)',marginTop:8,paddingTop:8}}>
    <Button size='small' loading={busy} disabled={busy} onClick={confirm}>{t('Reconcile upstream usage')}</Button>
    {failed&&<div style={{color:'var(--semi-color-warning)'}}>{t('Reconciliation failed or its result is unknown. Check the receipt before retrying.')}</div>}
    {result&&<div>
      <div>{t('Settlement status')}: {str(result.status)} · {result.already_applied===true?t('Existing receipt'):t('Reconciliation result')}</div>
      {receipt&&<div>{t('Previous quota')}: {receipt.old_quota??'—'} · {t('Corrected quota')}: {receipt.new_quota??'—'} · {t('Difference')}: {receipt.delta??'—'}</div>}
      {original&&corrected&&<div>Advisor quota: {original.advisor.toLocaleString()} → {corrected.advisor.toLocaleString()}</div>}
      <div>{result.status==='applied_log_pending'?t('Financial adjustment applied; log update pending. Retry the same request to recover the existing receipt.'):t('Refresh logs to view the latest persisted billing details.')}</div>
    </div>}
  </div>
}
export default function MultiModelBilling({other,recordedQuota,requestId,isAdmin}) {
  const {t}=useTranslation();
  const b=readMultiModelBilling(other);
  if (!b) return <div>{t('Multi-model billing')} · {renderQuota(recordedQuota,6)}<br/>{t('Billing details unavailable or unsupported')}</div>;
  const money=q=>finite(q)===undefined?'—':convertUSDToCurrency(q/b.unit,6);
  const count=q=>integer(q)?.toLocaleString()??'—';
  const warning=b.status!=='complete'||b.settlement!=='settled'||!b.consistent||b.total!==recordedQuota;
  const dims=[['Input tokens','input_tokens'],['Output tokens','output_tokens'],['Cache read','cache_read_input_tokens'],['Cache creation','cache_creation_input_tokens'],['5m cache','cache_creation_5m_input_tokens'],['1h cache','cache_creation_1h_input_tokens']];
  const factors=[['Model ratio','model_ratio'],['Output ratio','completion_ratio'],['Cache read ratio','cache_ratio'],['Cache creation ratio','cache_creation_ratio'],['5m cache ratio','cache_creation_ratio_5m'],['1h cache ratio','cache_creation_ratio_1h'],['Group ratio','group_ratio']];
  return <div className='space-y-2' style={{minWidth:0,overflowWrap:'anywhere'}}>
    <div><b>{t('Multi-model billing')} · Advisor × {b.calls}</b>　{money(recordedQuota)} ({recordedQuota.toLocaleString()} quota)</div>
    <div style={{color:warning?'var(--semi-color-warning)':'var(--semi-color-text-2)'}}>{t('Usage status')}: {b.status||'—'} · {t('Settlement status')}: {b.settlement||'—'} {(!b.consistent||b.total!==recordedQuota)&&<>· {t('Billing totals require review')}</>}</div>
    {!!b.reasons.length&&<div>{b.reasons.join(' · ')}</div>}
    {b.items.map(item=>{
      const kind=item.type, mode=str(item.billing_mode), p=obj(item.pricing), dynamic=obj(item.dynamic_pricing);
      return <div key={item.item_id} style={{border:'1px solid var(--semi-color-border)',borderRadius:6,padding:8,marginTop:6}}>
        <div><b>{kind==='advisor'?'Advisor':kind==='executor'?t('Executor model'):t('Other charges')} {str(item.model)} {kind==='advisor'&&item.iteration_index!=null?'#'+count(item.iteration_index):''}</b>　{money(item.quota)} · {count(item.quota)} quota</div>
        {kind!=='other'&&<div style={{display:'flex',flexWrap:'wrap',gap:8,marginTop:4}}>{dims.map(([label,k])=><span key={k}>{t(label)}: <b>{count(item[k])}</b></span>)}</div>}
        <div>{[mode,str(item.usage_source),str(item.pricing_status),str(item.matched_tier)].filter(Boolean).join(' · ')}</div>
        {p&&<details style={{marginTop:4}}><summary>{t('Recorded pricing factors')}</summary>
          <div style={{display:'flex',flexWrap:'wrap',gap:8}}>
            {mode==='fixed'?<span>{t('Fixed price')}: ${finite(p.model_price)??'—'} / call</span>:mode==='ratio'&&factors.map(([label,k])=><span key={k}>{t(label)}: {finite(p[k])??'—'}</span>)}
            {mode!=='ratio'&&<span>{t('Group ratio')}: {finite(p.group_ratio)??'—'}</span>}
            {dynamic&&<span>{t('Dynamic pricing')}: {t('Input ratio')} {finite(dynamic.input_ratio)??'—'} · {t('Output ratio')} {finite(dynamic.output_ratio)??'—'}</span>}
            {obj(p.other_ratios)&&Object.entries(p.other_ratios).filter(([,v])=>finite(v)!==undefined).map(([k,v])=><span key={k}>{k}: {v}</span>)}
          </div>
          {mode==='tiered_expr'&&str(p.expression)&&<pre style={{whiteSpace:'pre-wrap'}}>{p.expression}</pre>}
        </details>}
      </div>
    })}
    <div>{t('Executor model')} {money(b.executor)} + Advisor {money(b.advisor)} + {t('Other charges')} {money(b.otherQuota)} + {t('Rounding adjustment')} {money(b.rounding)}</div>
    <div><b>{t('Total')}: {money(b.total)} · {b.total.toLocaleString()} quota</b></div>
    <small>{t('Recorded amounts use the original quota conversion. Pricing factors are explanatory only.')}</small>
    {isAdmin&&requestId&&b.settlement==='settled'&&<MultiModelReconcile key={requestId} requestId={requestId}/>}
  </div>;
}
