import { apiFetch } from '@/lib/apiFetch'

export interface AlertRule {
  id: number
  name: string
  enabled: boolean
  kind: string
  params: string
  channels: string[]
  dedup_window_sec: number
  created_at: string
  updated_at: string
}

export interface AlertRuleInput {
  name: string
  kind: string
  params: string
  channels: string[]
  dedup_window_sec: number
  enabled: boolean
}

const BASE = '/api/v1/alert-rules'

async function req<T>(url: string, opts?: RequestInit): Promise<T> {
  const res = await apiFetch(url, { headers: { 'Content-Type': 'application/json' }, ...opts })
  const json = await res.json()
  if (!json.success) throw new Error(json.message ?? 'request failed')
  return json.data as T
}

export const alertApi = {
  list: () => req<{ items: AlertRule[]; total: number }>(BASE),
  create: (d: AlertRuleInput) => req<AlertRule>(BASE, { method: 'POST', body: JSON.stringify(d) }),
  update: (id: number, d: AlertRuleInput) => req<void>(`${BASE}/${id}`, { method: 'PUT', body: JSON.stringify(d) }),
  delete: (id: number) => req<void>(`${BASE}/${id}`, { method: 'DELETE' }),
}
