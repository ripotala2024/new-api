// Public consumption-log v1. Never derive a charge from a current model price.
type Obj = Record<string, unknown>
export const objectValue = (v: unknown): Obj | undefined =>
  v !== null && typeof v === 'object' && !Array.isArray(v) ? v as Obj : undefined
export const safeInt = (v: unknown): number | undefined =>
  typeof v === 'number' && Number.isSafeInteger(v) && v >= 0 ? v : undefined
export const finite = (v: unknown): number | undefined =>
  typeof v === 'number' && Number.isFinite(v) ? v : undefined
export const stringValue = (v: unknown): string =>
  typeof v === 'string' ? v : ''
export function hasMultiModelBilling(other: unknown): boolean {
  const o = objectValue(other)
  return !!o && Object.prototype.hasOwnProperty.call(o, 'multi_model_billing')
}
export function readMultiModelBilling(other: unknown) {
  const b = objectValue(objectValue(other)?.multi_model_billing)
  if (!b || b.version !== 1 || !Array.isArray(b.items) || b.items.length > 128) return undefined
  const calls = safeInt(b.advisor_calls)
  const total = safeInt(b.total_quota)
  const executor = safeInt(b.executor_quota)
  const advisor = safeInt(b.advisor_quota)
  const otherQuota = safeInt(b.other_quota)
  const rounding = finite(b.rounding_adjustment_quota)
  const unit = finite(b.quota_per_unit)
  if (calls === undefined || total === undefined || executor === undefined ||
      advisor === undefined || otherQuota === undefined || rounding === undefined ||
      !Number.isSafeInteger(rounding) || unit === undefined || unit <= 0) return undefined
  const items: Obj[] = []
  const ids = new Set<string>()
  for (const raw of b.items) {
    const item = objectValue(raw)
    const id = stringValue(item?.item_id)
    if (!item || !id || ids.has(id) || !['executor','advisor','other'].includes(stringValue(item.type))) return undefined
    if (item.quota != null && safeInt(item.quota) === undefined) return undefined
    ids.add(id)
    items.push(item)
  }
  const itemTotal = (type: string) => items.filter(i => i.type === type).reduce((n, i) => n + (safeInt(i.quota) ?? 0), 0)
  const consistent = items.filter(i=>i.type === 'executor').length === 1 &&
    items.filter(i=>i.type === 'advisor').length === calls &&
    itemTotal('executor') === executor && itemTotal('advisor') === advisor &&
    itemTotal('other') === otherQuota && executor + advisor + otherQuota + rounding === total
  return { calls, total, executor, advisor, otherQuota, rounding, unit, items,
    consistent, status: stringValue(b.status), settlement: stringValue(b.settlement_status),
    reasons: Array.isArray(b.reason_codes) ? b.reason_codes.filter((v): v is string => typeof v === 'string') : [] }
}
