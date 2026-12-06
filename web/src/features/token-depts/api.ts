/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { api } from '@/lib/api'

import type {
  ApiResponse,
  DeptToken,
  DiagnoseAllDeptSummary,
  DiagnoseResponse,
  GetAllTokenDeptsAdminParams,
  GetTokenDeptsParams,
  TokenDept,
  TokenDeptListData,
  TokenDeptPayload,
} from './types'

// ============================================================================
// Token Dept CRUD
// ============================================================================

// Get the current user's token depts (paginated, each row carries token_count)
export async function getTokenDepts(
  params: GetTokenDeptsParams = {}
): Promise<ApiResponse<TokenDeptListData>> {
  const { p = 1, page_size = 20 } = params
  const res = await api.get('/api/token-dept/', { params: { p, page_size } })
  return res.data
}

// Admin: all token depts across users, optionally filtered by user_id
export async function getAllTokenDeptsAdmin(
  params: GetAllTokenDeptsAdminParams = {}
): Promise<ApiResponse<TokenDeptListData>> {
  const { p = 1, page_size = 20, user_id } = params
  const res = await api.get('/api/token-dept/all', {
    params: { p, page_size, ...(user_id ? { user_id } : {}) },
  })
  return res.data
}

export async function createTokenDept(
  payload: TokenDeptPayload
): Promise<ApiResponse<TokenDept>> {
  const res = await api.post('/api/token-dept/', payload)
  return res.data
}

// Update takes the id in the BODY, not the path (backend: PUT /api/token-dept/)
export async function updateTokenDept(
  payload: TokenDeptPayload & { id: number }
): Promise<ApiResponse<TokenDept>> {
  const res = await api.put('/api/token-dept/', payload)
  return res.data
}

export async function deleteTokenDept(id: number): Promise<ApiResponse> {
  const res = await api.delete(`/api/token-dept/${id}`)
  return res.data
}

// ============================================================================
// Dept membership
// ============================================================================

export async function getTokenDeptTokens(
  id: number
): Promise<ApiResponse<DeptToken[]>> {
  const res = await api.get(`/api/token-dept/${id}/tokens`)
  return res.data
}

/**
 * Replace a dept's membership wholesale.
 *
 * The backend unlinks every current member first, then assigns `tokenIds`, so
 * this is a full SET operation — sending a partial list removes the omitted
 * tokens. Reassigning a token that belongs to another dept also recalculates
 * that source dept's used_quota.
 */
export async function updateTokenDeptTokens(
  id: number,
  tokenIds: number[]
): Promise<ApiResponse> {
  const res = await api.put(`/api/token-dept/${id}/tokens`, {
    token_ids: tokenIds,
  })
  return res.data
}

// ============================================================================
// Diagnose
// ============================================================================

export async function diagnoseTokenDept(
  id: number
): Promise<ApiResponse<DiagnoseResponse>> {
  const res = await api.get(`/api/token-dept/${id}/diagnose`)
  return res.data
}

export async function diagnoseAllTokenDepts(): Promise<
  ApiResponse<DiagnoseAllDeptSummary[]>
> {
  const res = await api.get('/api/token-dept/diagnose-all')
  return res.data
}

// ============================================================================
// Candidate keys for dept membership
// ============================================================================

/** The backend clamps page_size to 100 (common/page_info.go), so pages are 100. */
const TOKEN_PAGE_SIZE = 100
/** Safety stop so a backend paging bug cannot spin this forever. */
const MAX_TOKEN_PAGES = 100

/**
 * Fetch every key the user owns, following pagination to the end.
 *
 * Paging matters: `page_size` is clamped to 100 server-side, so a single
 * large-page request silently truncates and anyone with more than 100 keys
 * could never assign the remainder to a dept.
 */
export async function getAllUserTokensForDept(): Promise<DeptToken[]> {
  const collected: DeptToken[] = []

  for (let page = 1; page <= MAX_TOKEN_PAGES; page++) {
    const res = await api.get('/api/token/', {
      params: { p: page, page_size: TOKEN_PAGE_SIZE },
    })
    const body = res.data as ApiResponse<{
      items?: DeptToken[]
      total?: number
    }>
    if (!body.success) {
      throw new Error(body.message || 'Failed to load keys')
    }

    const items = body.data?.items ?? []
    collected.push(...items)

    const total = body.data?.total ?? collected.length
    if (items.length === 0 || collected.length >= total) break
  }

  return collected
}

/**
 * Fetch every dept the user owns, following pagination to the end.
 *
 * Used by the key form's dept picker, which needs the full list rather than a
 * page. Same server-side `page_size` clamp applies as in
 * {@link getAllUserTokensForDept}, so this pages too.
 */
export async function getAllUserTokenDepts(): Promise<TokenDept[]> {
  const collected: TokenDept[] = []

  for (let page = 1; page <= MAX_TOKEN_PAGES; page++) {
    const body = await getTokenDepts({ p: page, page_size: TOKEN_PAGE_SIZE })
    if (!body.success) {
      throw new Error(body.message || 'Failed to load depts')
    }

    const items = body.data?.items ?? []
    collected.push(...items)

    const total = body.data?.total ?? collected.length
    if (items.length === 0 || collected.length >= total) break
  }

  return collected
}
