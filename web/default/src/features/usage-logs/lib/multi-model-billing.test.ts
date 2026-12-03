import { describe, expect, it } from 'vitest'
import { hasMultiModelBilling, readMultiModelBilling } from './multi-model-billing'

const fixture = () => ({
  version: 1, status: 'complete', settlement_status: 'settled',
  advisor_calls: 2, executor_quota: 100, advisor_quota: 201,
  other_quota: 5, rounding_adjustment_quota: -1, total_quota: 305, quota_per_unit: 500000,
  items: [
    { type: 'executor', item_id: 'main', model: 'sonnet', quota: 100 },
    { type: 'advisor', item_id: 'a1', model: 'opus', quota: 100 },
    { type: 'advisor', item_id: 'a2', model: 'opus', quota: 101 },
    { type: 'other', item_id: 'tool', quota: 5 },
  ],
})

describe('public multi-model billing log', () => {
  it('keeps one request total and negative rounding adjustment', () => {
    const b = readMultiModelBilling({ multi_model_billing: fixture() })
    expect(b?.consistent).toBe(true)
    expect(b?.calls).toBe(2)
    expect(b?.total).toBe(305)
    expect(b?.unit).toBe(500000)
  })
  it('never treats unknown or malformed version as a legacy log', () => {
    expect(hasMultiModelBilling({ multi_model_billing: null })).toBe(true)
    expect(readMultiModelBilling({ multi_model_billing: { version: 99 } })).toBeUndefined()
    expect(hasMultiModelBilling({})).toBe(false)
  })
  it('identifies amount and call-count discrepancies', () => {
    expect(readMultiModelBilling({ multi_model_billing: { ...fixture(), total_quota: 306 } })?.consistent).toBe(false)
    expect(readMultiModelBilling({ multi_model_billing: { ...fixture(), advisor_calls: 1 } })?.consistent).toBe(false)
  })
  it('keeps unpriced advisor quota unknown in partial records', () => {
    const f = fixture()
    const b = readMultiModelBilling({ multi_model_billing: { ...f, status: 'pending_reconciliation',
      advisor_quota: 100, total_quota: 204, items: f.items.map(i => i.item_id === 'a2' ? { ...i, quota: null } : i) } })
    expect(b?.consistent).toBe(true)
    expect(b?.status).toBe('pending_reconciliation')
    expect(b?.items.find(i => i.item_id === 'a2')?.quota).toBeNull()
  })
  it('rejects unsafe numeric and duplicate identities', () => {
    const f = fixture()
    expect(readMultiModelBilling({ multi_model_billing: { ...f, total_quota: Number.MAX_SAFE_INTEGER + 1 } })).toBeUndefined()
    expect(readMultiModelBilling({ multi_model_billing: { ...f, items: [f.items[0], f.items[0]] } })).toBeUndefined()
  })
})
