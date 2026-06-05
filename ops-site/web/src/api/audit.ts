import { useQuery } from '@tanstack/react-query'
import { apiFetch } from '@/lib/apiFetch'

export interface AuditLogItem {
  id: number
  ts: string
  actor: string
  actor_kind: string
  object_type: string
  object_id: string
  action: string
  before_json: string
  after_json: string
  context: Record<string, unknown>
}

export interface ListAuditLogsRequest {
  actor?: string
  actor_kind?: string
  object_type?: string
  action?: string
  from?: string
  to?: string
  limit?: number
  offset?: number
}

interface AuditLogsData {
  items: AuditLogItem[]
  total: number
  limit: number
  offset: number
}

async function fetchAuditLogs(req: ListAuditLogsRequest): Promise<AuditLogsData> {
  const params = new URLSearchParams()
  Object.entries(req).forEach(([k, v]) => {
    if (v !== undefined && v !== '') params.set(k, String(v))
  })
  const res = await apiFetch(`/api/v1/audit-logs?${params}`)
  if (!res.ok) throw new Error(`audit-logs fetch failed: ${res.status}`)
  const json = await res.json()
  return json.data as AuditLogsData
}

export function useAuditLogs(req: ListAuditLogsRequest) {
  return useQuery({
    queryKey: ['audit', 'list', req],
    queryFn: () => fetchAuditLogs(req),
  })
}
