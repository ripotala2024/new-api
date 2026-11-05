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

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

/**
 * A token dept (key pool). Mirrors `model.TokenDept` in the Go backend.
 *
 * NOTE: `quota_limit === 0` means UNLIMITED, not "zero budget". The backend
 * relies on this sentinel throughout, so never render 0 as "$0".
 */
export interface TokenDept {
  id: number
  user_id: number
  name: string
  quota_limit: number
  used_quota: number
  model_limits_enabled: boolean
  /** Comma-separated model names. Empty string when unset. */
  model_limits: string
  /** 1 = enabled, 0 = disabled. */
  status: number
  created_at: number
}

/** List rows carry an extra token_count the plain model does not have. */
export interface TokenDeptWithCount extends TokenDept {
  token_count: number
}

export interface TokenDeptListData {
  items: TokenDeptWithCount[]
  total: number
  page: number
  page_size: number
}

export interface GetTokenDeptsParams {
  p?: number
  page_size?: number
}

export interface GetAllTokenDeptsAdminParams extends GetTokenDeptsParams {
  user_id?: number
}

/** Create/update payload. `id` is required on update, absent on create. */
export interface TokenDeptPayload {
  id?: number
  name: string
  quota_limit: number
  model_limits_enabled: boolean
  model_limits: string
  status: number
}

// ============================================================================
// Diagnose
// ============================================================================

/**
 * Every warning type the backend can emit (controller/token_dept.go).
 * Dept-level: dept_quota_exceeds_user, token_quota_sum_exceeds_dept.
 * Token-level: the rest.
 */
export type DiagnoseWarningType =
  | 'no_effective_models'
  | 'empty_intersection'
  | 'all_effective_models_unavailable'
  | 'token_model_exceeds_dept'
  | 'token_no_limit_but_dept_limited'
  | 'some_effective_models_unavailable'
  | 'dept_quota_exceeds_user'
  | 'token_quota_sum_exceeds_dept'

export interface DiagnoseWarning {
  type: DiagnoseWarningType | string
  models?: string[]
}

export interface DiagnoseTokenResult {
  token_id: number
  token_name: string
  token_group: string
  token_model_limits?: string[]
  group_available_models: string[]
  effective_models: string[]
  warnings: DiagnoseWarning[]
}

/** Response of GET /api/token-dept/:id/diagnose — warnings are STRUCTURED. */
export interface DiagnoseResponse {
  dept_name: string
  dept_models: string[]
  dept_model_limit_enabled: boolean
  dept_warnings: DiagnoseWarning[]
  token_results: DiagnoseTokenResult[]
  has_issues: boolean
}

/**
 * Response of GET /api/token-dept/diagnose-all — note the shape differs from the
 * single-dept endpoint: `issues` here are FLAT STRINGS, optionally carrying
 * models after a colon (`"token_model_exceeds_dept:gpt-4,gpt-4o"`). Parse with
 * `parseDiagnoseIssue()`; do not reuse the structured warning renderer.
 */
export interface DiagnoseAllTokenIssue {
  token_id: number
  token_name: string
  token_group: string
  issues: string[]
}

export interface DiagnoseAllDeptSummary {
  dept_id: number
  dept_name: string
  dept_models: string[]
  dept_issues?: string[]
  has_issues: boolean
  issue_count: number
  token_issues: DiagnoseAllTokenIssue[]
}

// ============================================================================
// Dialogs
// ============================================================================

export type TokenDeptsDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'tokens'
  | 'diagnose'
  | 'diagnose-all'

/** A token as returned by GET /api/token-dept/:id/tokens (masked). */
export interface DeptToken {
  id: number
  name: string
  /** The dept this token currently belongs to; 0 when unassigned. */
  dept_id: number
  group: string
  remain_quota: number
  used_quota: number
  unlimited_quota: boolean
  status: number
}
