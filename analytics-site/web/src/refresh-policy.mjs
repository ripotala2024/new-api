// Status polling is not a query refresh clock.
export const AUTO_QUERY_MIN_MS=120_000
export const bulkImportActive=status=>['running','stopping'].includes(status?.sync?.bulk_import?.state)
export function automaticRefreshDue(now,last,syncIntervalSeconds,bulkCompletedAt=0){
 const seconds=Number(syncIntervalSeconds)
 const interval=Math.max(AUTO_QUERY_MIN_MS,Number.isFinite(seconds)&&seconds>0?seconds*1000:0)
 return bulkCompletedAt>last||now-last>=interval
}
