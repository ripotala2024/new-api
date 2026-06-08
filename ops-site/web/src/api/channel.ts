import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiFetch } from '@/lib/apiFetch'

// ============================================================================
// Type Definitions (Story 1.4 + 1.5)
// ============================================================================

export interface ProbeHistory {
  status_code: number
  error_category: string
  latency_ms: number
  created_at: string
}

export interface ChannelDetail {
  system: {
    id: number
    name: string
    type: string
    base_url: string
    status: string
    models: string[]
    key_masked: string
  }
  upstream: {
    last_10_probes: ProbeHistory[]
    success_rate: number
    avg_latency_ms: number
    latest_metadata: {
      models?: string[]
      rate_limit?: { rpm: string; tpm: string }
      quota?: unknown
    } | null
    last_probe_ts: string | null
  }
}

export interface ManualProbeResult {
  channel_id: number
  endpoint: string
  http_status: number
  success: boolean
  error_msg?: string
  duration_ms: number
  metadata_json?: string
  ts: string
}

export interface ChannelListItem {
  id: number
  name: string
  type: string
  type_raw: number
  status: string
  status_raw: number
  group?: string
  tag?: string
  last_probe_status?: string
  last_probe_ts?: string
  last_probe_http_status?: number
  last_probe_error_msg?: string
}

export interface BatchProbeResultItem {
  channel_id: number
  http_status: number
  success: boolean
  error_msg?: string
  duration_ms: number
  skipped?: boolean
  skip_reason?: string
}

// ============================================================================
// API Functions
// ============================================================================

const API_BASE = '/api/v1'

async function fetchChannelDetail(channelId: number): Promise<ChannelDetail> {
  const res = await apiFetch(`${API_BASE}/channels/${channelId}/detail`)
  if (!res.ok) throw new Error(`channel detail fetch failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.error || 'Failed to fetch channel detail')
  return json.data as ChannelDetail
}

async function manualProbeChannel(channelId: number): Promise<ManualProbeResult> {
  const res = await apiFetch(`${API_BASE}/channels/${channelId}/probe`, {
    method: 'POST',
  })
  if (!res.ok) throw new Error(`manual probe failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.error || 'Failed to probe channel')
  return json.data as ManualProbeResult
}

async function restoreChannel(channelId: number): Promise<void> {
  const res = await apiFetch(`${API_BASE}/channels/${channelId}/restore`, {
    method: 'POST',
  })
  if (!res.ok) throw new Error(`restore channel failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.error || 'Failed to restore channel')
}

async function fetchChannelList(): Promise<ChannelListItem[]> {
  const res = await apiFetch(`${API_BASE}/channels`)
  if (!res.ok) throw new Error(`channel list fetch failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.error || 'Failed to fetch channel list')
  return json.data as ChannelListItem[]
}

async function batchProbeChannels(channelIds: number[]): Promise<BatchProbeResultItem[]> {
  const res = await apiFetch(`${API_BASE}/channels/probe-batch`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ channel_ids: channelIds }),
  })
  if (!res.ok) throw new Error(`batch probe failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.error || 'Failed to batch probe')
  return json.data as BatchProbeResultItem[]
}

// ============================================================================
// React Query Hooks
// ============================================================================

export function useChannelDetail(channelId: number) {
  return useQuery({
    queryKey: ['channel', 'detail', channelId],
    queryFn: () => fetchChannelDetail(channelId),
  })
}

export function useManualProbe() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (channelId: number) => manualProbeChannel(channelId),
    onSuccess: (_, channelId) => {
      // Invalidate channel detail to refresh probe history
      queryClient.invalidateQueries({ queryKey: ['channel', 'detail', channelId] })
      // Invalidate list to refresh table
      queryClient.invalidateQueries({ queryKey: ['channel', 'list'] })
    },
  })
}

export function useRestoreChannel() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (channelId: number) => restoreChannel(channelId),
    onSuccess: (_, channelId) => {
      // Invalidate channel detail to refresh status
      queryClient.invalidateQueries({ queryKey: ['channel', 'detail', channelId] })
      // Invalidate list to refresh table
      queryClient.invalidateQueries({ queryKey: ['channel', 'list'] })
    },
  })
}

export function useChannelList() {
  return useQuery({
    queryKey: ['channel', 'list'],
    queryFn: fetchChannelList,
  })
}

export function useBatchProbe() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (channelIds: number[]) => batchProbeChannels(channelIds),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['channel', 'list'] })
    },
  })
}
