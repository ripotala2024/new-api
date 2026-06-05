import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiFetch } from '@/lib/apiFetch'

// ============================================================================
// Type Definitions (Story 6.1 + 6.2)
// ============================================================================

export interface PortalLink {
  id: number
  name: string
  url: string
  category: string
  region?: string
  icon?: string
  display_order: number
  open_mode: 'new_tab' | 'same_tab'
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface CategoryGroup {
  name: string
  links: PortalLink[]
}

export interface CreatePortalLinkInput {
  name: string
  url: string
  category: string
  region?: string
  icon?: string
  display_order?: number
  open_mode?: 'new_tab' | 'same_tab'
  enabled?: boolean
}

export type UpdatePortalLinkInput = Partial<CreatePortalLinkInput>

// ============================================================================
// Fetch helpers (private)
// ============================================================================

const API_BASE = '/api/v1'

async function fetchPortalLinksGrouped(): Promise<CategoryGroup[]> {
  const res = await apiFetch(`${API_BASE}/portal-links`)
  if (!res.ok) throw new Error(`portal-links fetch failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.message || 'Failed to fetch portal links')
  return json.data.categories as CategoryGroup[]
}

async function fetchPortalLinksAdmin(): Promise<PortalLink[]> {
  const res = await apiFetch(`${API_BASE}/portal-links?include_disabled=1`)
  if (!res.ok) throw new Error(`portal-links admin fetch failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.message || 'Failed to fetch portal links (admin)')
  return json.data.items as PortalLink[]
}

async function createPortalLink(input: CreatePortalLinkInput): Promise<PortalLink> {
  const res = await apiFetch(`${API_BASE}/portal-links`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  })
  if (!res.ok) throw new Error(`create portal-link failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.message || 'Failed to create portal link')
  return json.data as PortalLink
}

async function updatePortalLink(id: number, input: UpdatePortalLinkInput): Promise<PortalLink> {
  const res = await apiFetch(`${API_BASE}/portal-links/${id}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  })
  if (!res.ok) throw new Error(`update portal-link failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.message || 'Failed to update portal link')
  return json.data as PortalLink
}

async function deletePortalLink(id: number): Promise<void> {
  const res = await apiFetch(`${API_BASE}/portal-links/${id}`, { method: 'DELETE' })
  if (!res.ok) throw new Error(`delete portal-link failed: ${res.status}`)
  const json = await res.json()
  if (!json.success) throw new Error(json.message || 'Failed to delete portal link')
}

// ============================================================================
// React-Query hooks
// ============================================================================

/** Public browse view: grouped by category, only enabled links */
export function usePortalLinksGrouped() {
  return useQuery({
    queryKey: ['portal-links', 'grouped'],
    queryFn: fetchPortalLinksGrouped,
    staleTime: 0,
  })
}

/** Admin view: all links including disabled */
export function usePortalLinksAdmin() {
  return useQuery({
    queryKey: ['portal-links', 'admin'],
    queryFn: fetchPortalLinksAdmin,
    staleTime: 0,
  })
}

function invalidatePortalLinks(qc: ReturnType<typeof useQueryClient>) {
  qc.invalidateQueries({ queryKey: ['portal-links'] })
}

export function useCreatePortalLink() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: CreatePortalLinkInput) => createPortalLink(input),
    onSuccess: () => invalidatePortalLinks(qc),
  })
}

export function useUpdatePortalLink() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, input }: { id: number; input: UpdatePortalLinkInput }) =>
      updatePortalLink(id, input),
    onSuccess: () => invalidatePortalLinks(qc),
  })
}

export function useDeletePortalLink() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => deletePortalLink(id),
    onSuccess: () => invalidatePortalLinks(qc),
  })
}
