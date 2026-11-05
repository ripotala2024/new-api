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
  AdjustApiKeyQuotaRequest,
  AdjustApiKeyQuotaResult,
  ApiKey,
  ApiResponse,
  GetApiKeysParams,
  GetApiKeysResponse,
  SearchApiKeysParams,
  ApiKeyFormData,
  TokenAutoGroupsConfig,
} from './types'

// ============================================================================
// API Key Management
// ============================================================================

// Get paginated API keys list
export async function getApiKeys(
  params: GetApiKeysParams = {}
): Promise<GetApiKeysResponse> {
  const { p = 1, size = 10 } = params
  const res = await api.get(`/api/token/?p=${p}&size=${size}`)
  return res.data
}

// Search API keys by keyword or token (with pagination)
export async function searchApiKeys(
  params: SearchApiKeysParams
): Promise<GetApiKeysResponse> {
  const { keyword = '', token = '', p, size } = params
  const queryParams = new URLSearchParams()
  if (keyword) queryParams.set('keyword', keyword)
  if (token) queryParams.set('token', token)
  if (p != null) queryParams.set('p', String(p))
  if (size != null) queryParams.set('size', String(size))
  const res = await api.get(`/api/token/search?${queryParams.toString()}`)
  return res.data
}

// Get single API key by ID
export async function getApiKey(id: number): Promise<ApiResponse<ApiKey>> {
  const res = await api.get(`/api/token/${id}`)
  return res.data
}

// Get the current user's global Auto order and the per-token selection limit.
export async function getTokenAutoGroups(): Promise<
  ApiResponse<TokenAutoGroupsConfig>
> {
  const res = await api.get('/api/token/auto-groups')
  return res.data
}

// Create a new API key
export async function createApiKey(
  data: ApiKeyFormData
): Promise<ApiResponse<ApiKey>> {
  const res = await api.post('/api/token/', data)
  return res.data
}

// Update an existing API key
export async function updateApiKey(
  data: ApiKeyFormData & { id: number }
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/', data)
  return res.data
}

// Delete a single API key
export async function deleteApiKey(id: number): Promise<ApiResponse> {
  const res = await api.delete(`/api/token/${id}/`)
  return res.data
}

// Batch delete multiple API keys
export async function batchDeleteApiKeys(
  ids: number[]
): Promise<ApiResponse<number>> {
  const res = await api.post('/api/token/batch', { ids })
  return res.data
}

// Update API key status (enable/disable)
export async function updateApiKeyStatus(
  id: number,
  status: number
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/?status_only=true', { id, status })
  return res.data
}

// Fetch the real (unmasked) key for a token by ID
export async function fetchTokenKey(
  id: number
): Promise<{ success: boolean; message?: string; data?: { key: string } }> {
  const res = await api.post(`/api/token/${id}/key`)
  return res.data
}

// Batch fetch real (unmasked) keys for multiple tokens
export async function fetchTokenKeysBatch(ids: number[]): Promise<{
  success: boolean
  message?: string
  data?: { keys: Record<number, string> }
}> {
  const res = await api.post('/api/token/batch/keys', { ids })
  return res.data
}

// ============================================================================
// Admin API Key Management（仅 role >= 10 可调用）
// ============================================================================

// 管理员：分页查询所有用户令牌
export async function getAllApiKeysAdmin(
  params: GetApiKeysParams = {}
): Promise<GetApiKeysResponse> {
  const { p = 1, size = 10 } = params
  const res = await api.get(`/api/token/all?p=${p}&page_size=${size}`)
  return res.data
}

// 管理员：多维搜索所有用户令牌
export async function searchAllApiKeysAdmin(
  params: SearchApiKeysParams & {
    username?: string
    group?: string
    status?: number
  }
): Promise<{ success: boolean; message?: string; data?: ApiKey[] }> {
  const {
    keyword = '',
    token = '',
    username = '',
    group = '',
    status,
    p,
    size,
  } = params
  const queryParams = new URLSearchParams()
  if (keyword) queryParams.set('keyword', keyword)
  if (token) queryParams.set('token', token)
  if (username) queryParams.set('username', username)
  if (group) queryParams.set('group', group)
  if (status !== undefined) queryParams.set('status', String(status))
  if (p != null) queryParams.set('p', String(p))
  if (size != null) queryParams.set('page_size', String(size))
  const res = await api.get(`/api/token/all/search?${queryParams.toString()}`)
  return res.data
}

// 管理员：跨用户更新令牌
export async function updateApiKeyAdmin(
  data: ApiKeyFormData & { id: number }
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/all', data)
  return res.data
}

// 管理员：跨用户更新令牌状态
export async function updateApiKeyStatusAdmin(
  id: number,
  status: number
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/all?status_only=true', { id, status })
  return res.data
}

// 管理员：跨用户删除令牌
export async function deleteApiKeyAdmin(id: number): Promise<ApiResponse> {
  const res = await api.delete(`/api/token/all/${id}`)
  return res.data
}

// 管理员：跨用户获取单个令牌的明文密钥
export async function fetchTokenKeyAdmin(
  id: number
): Promise<{ success: boolean; message?: string; data?: { key: string } }> {
  const res = await api.post(`/api/token/all/${id}/key`)
  return res.data
}

// 管理员：跨用户批量获取令牌的明文密钥
export async function fetchTokenKeysBatchAdmin(ids: number[]): Promise<{
  success: boolean
  message?: string
  data?: { keys: Record<number, string> }
}> {
  const res = await api.post('/api/token/all/batch/keys', { ids })
  return res.data
}

/**
 * 调整令牌余额。
 *
 * 刻意只有增量语义（`add` / `subtract`）而没有「改为某个值」：余额是并发热字段，
 * 「改为」要先读当前值再写回，而读到的值在操作者填写期间就可能被扣费改变，
 * 覆盖写会把那笔扣费抹掉（少扣费）。后端用 SQL 原子表达式
 * `remain_quota = remain_quota + delta` 落库，与并发扣费天然不冲突。
 * 详见 `controller/token.go` 的 `AdjustTokenQuotaAdmin` 注释。
 *
 * `value` 是 quota 原始单位的正数，方向由 `mode` 表达，不要传负数。
 */
export async function adjustApiKeyQuota(
  id: number,
  payload: AdjustApiKeyQuotaRequest,
  useAdminEndpoint: boolean
): Promise<ApiResponse<AdjustApiKeyQuotaResult>> {
  const res = await api.post(
    useAdminEndpoint ? `/api/token/all/${id}/quota` : `/api/token/${id}/quota`,
    payload
  )
  return res.data
}
