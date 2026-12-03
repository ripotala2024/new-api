import { useTranslation } from 'react-i18next'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatLogQuota } from '@/lib/format'
import { finite, objectValue, readMultiModelBilling, safeInt, stringValue } from '../lib/multi-model-billing'

export function MultiModelBillingPanel({ other, recordedQuota }: { other: unknown; recordedQuota: number }) {
  const { t } = useTranslation()
  const b = readMultiModelBilling(other)
  if (!b) return <div className='rounded-md border p-3 text-sm'>
    <div className='font-medium'>{t('Multi-model billing')}</div>
    <div>{t('Recorded charge')}: {formatLogQuota(recordedQuota)}</div>
    <p className='text-amber-600 dark:text-amber-400'>{t('Billing details unavailable or unsupported')}</p>
  </div>
  const money = (q: unknown) => {
    const n = finite(q)
    return n === undefined ? '—' : formatBillingCurrencyFromUSD(n / b.unit, { digitsLarge: 6, digitsSmall: 6, abbreviate: false })
  }
  const count = (v: unknown) => safeInt(v)?.toLocaleString() ?? '—'
  const warning = b.status !== 'complete' || b.settlement !== 'settled' || !b.consistent || b.total !== recordedQuota
  const factors = [
    ['Model ratio','model_ratio'], ['Output ratio','completion_ratio'], ['Cache read ratio','cache_ratio'],
    ['Cache creation ratio','cache_creation_ratio'], ['5m cache ratio','cache_creation_ratio_5m'],
    ['1h cache ratio','cache_creation_ratio_1h'], ['Group ratio','group_ratio']
  ]
  return <section className='min-w-0 space-y-3 rounded-md border p-3'>
    <div className='flex flex-wrap items-center justify-between gap-2'>
      <h3 className='text-sm font-semibold'>{t('Multi-model billing')} · Advisor × {b.calls}</h3>
      <div className='text-sm font-semibold tabular-nums'>{money(recordedQuota)} ({recordedQuota.toLocaleString()} quota)</div>
    </div>
    <p className={warning ? 'text-xs text-amber-600 dark:text-amber-400' : 'text-xs text-muted-foreground'}>
      {t('Usage status')}: {b.status || '—'} · {t('Settlement status')}: {b.settlement || '—'}
      {(!b.consistent || b.total !== recordedQuota) && <> · {t('Billing totals require review')}</>}
    </p>
    {!!b.reasons.length && <p className='break-all text-xs text-muted-foreground'>{b.reasons.join(' · ')}</p>}
    <div className='space-y-2'>
      {b.items.map(item => {
        const p = objectValue(item.pricing)
        const dynamic = objectValue(item.dynamic_pricing)
        const kind = stringValue(item.type)
        const mode = stringValue(item.billing_mode)
        const label = kind === 'advisor' ? 'Advisor' : kind === 'executor' ? t('Executor model') : t('Other charges')
        const dims = [
          ['Input tokens','input_tokens'], ['Output tokens','output_tokens'], ['Cache read','cache_read_input_tokens'],
          ['Cache creation','cache_creation_input_tokens'], ['5m cache','cache_creation_5m_input_tokens'], ['1h cache','cache_creation_1h_input_tokens']
        ]
        return <div key={stringValue(item.item_id)} className='min-w-0 rounded-md border bg-muted/20 p-2 text-xs'>
          <div className='flex flex-wrap justify-between gap-2 font-medium'>
            <span className='break-all'>{label} {stringValue(item.model)} {kind === 'advisor' && item.iteration_index != null ? '#' + count(item.iteration_index) : ''}</span>
            <span className='tabular-nums'>{money(item.quota)} · {count(item.quota)} quota</span>
          </div>
          {kind !== 'other' && <div className='mt-2 grid grid-cols-2 gap-1 sm:grid-cols-3'>
            {dims.map(([name,key]) => <div key={key}>{t(name)}: <b className='tabular-nums'>{count(item[key])}</b></div>)}
          </div>}
          <div className='mt-1 break-all text-muted-foreground'>{[mode,stringValue(item.usage_source),stringValue(item.pricing_status),stringValue(item.matched_tier)].filter(Boolean).join(' · ')}</div>
          {p && <details className='mt-2'>
            <summary className='cursor-pointer'>{t('Recorded pricing factors')}</summary>
            <div className='mt-1 flex flex-wrap gap-x-3 gap-y-1 break-all'>
              {mode === 'fixed' ? <span>{t('Fixed price')}: ${finite(p.model_price) ?? '—'} / call</span> : mode === 'ratio' && factors.map(([name,key]) => <span key={key}>{t(name)}: {finite(p[key]) ?? '—'}</span>)}
              {mode !== 'ratio' && <span>{t('Group ratio')}: {finite(p.group_ratio) ?? '—'}</span>}
              {dynamic && <span>{t('Dynamic pricing')}: {t('Input ratio')} {finite(dynamic.input_ratio) ?? '—'} · {t('Output ratio')} {finite(dynamic.output_ratio) ?? '—'}</span>}
              {objectValue(p.other_ratios) && Object.entries(objectValue(p.other_ratios)!).filter(([,v])=>finite(v)!==undefined).map(([k,v])=><span key={k}>{k}: {String(v)}</span>)}
            </div>
            {mode === 'tiered_expr' && stringValue(p.expression) && <pre className='mt-2 whitespace-pre-wrap break-all'>{stringValue(p.expression)}</pre>}
          </details>}
        </div>
      })}
    </div>
    <div className='border-t pt-2 text-xs tabular-nums'>
      {t('Executor model')} {money(b.executor)} + Advisor {money(b.advisor)} + {t('Other charges')} {money(b.otherQuota)} + {t('Rounding adjustment')} {money(b.rounding)}
      <div className='font-medium'>{t('Total')}: {money(b.total)} · {b.total.toLocaleString()} quota</div>
      <p className='mt-1 text-muted-foreground'>{t('Recorded amounts use the original quota conversion. Pricing factors are explanatory only.')}</p>
    </div>
  </section>
}
