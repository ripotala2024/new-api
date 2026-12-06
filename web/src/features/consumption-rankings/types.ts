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

/**
 * Consumption rankings (`/api/log/ranking` and friends).
 *
 * NOT the same feature as `features/rankings`, which consumes the upstream
 * `GET /api/rankings` public model-popularity board. This one aggregates spend
 * per user/token/group/model/channel from the log database and is admin- or
 * self-scoped.
 */

/**
 * Aggregation dimension.
 *
 * Three different allow-lists exist on the backend and they are NOT
 * interchangeable:
 * - admin query (`validAdminScopes`): user, token, group, model, channel
 * - self query (`validUserScopes`):   token, group, model
 * - CSV export (`validRankingExportScopes`): token, group, model, channel
 *
 * Note that export excludes `user` even though the admin query allows it.
 */
export type RankingScope = 'user' | 'token' | 'group' | 'model' | 'channel'

export const ADMIN_SCOPES: RankingScope[] = [
  'user',
  'token',
  'group',
  'model',
  'channel',
]

export const SELF_SCOPES: RankingScope[] = ['token', 'group', 'model']

export const EXPORTABLE_SCOPES: RankingScope[] = [
  'token',
  'group',
  'model',
  'channel',
]

/**
 * Scopes that accept the server-side `username` filter.
 *
 * Only meaningful for admins: the self endpoint always passes an empty
 * username and scopes the query by the caller's own user id, so sending one
 * would be silently ignored (`controller/ranking.go:321`).
 */
export const USERNAME_FILTER_SCOPES: RankingScope[] = [
  'token',
  'group',
  'model',
  'channel',
]

/** Time window presets accepted by `parsePeriodToTimeRange`. */
export type RankingPeriod =
  | 'today'
  | 'week'
  | 'month'
  | 'last7'
  | 'last30'
  | 'last90'
  | 'last180'
  | 'all'
  | 'custom'

/** Row limits the backend honours; anything else falls back to 50. */
export const RANKING_LIMITS = [50, 100, 200] as const

export type RankingItem = {
  id: number
  name: string
  user_name?: string
  group?: string
  quota: number
  /** Pre-group-ratio amount, derived by the backend as SUM(quota / ratio). */
  original_quota: number
  prompt_tokens: number
  completion_tokens: number
  cache_tokens: number
  cache_creation_tokens: number
  total_tokens: number
  request_count: number
  error_count: number
  /** Percentage, already computed by the backend. */
  error_rate: number
  avg_use_time: number
  /** Failed on this channel but another channel ultimately succeeded. */
  retry_success_count: number
  /** Failed on this channel and the request ultimately failed too. */
  retry_failed_count: number
  /** Failed without triggering a retry (empty request_id). */
  direct_error_count: number
}

export type RankingPagination = {
  page: number
  page_size: number
  total: number
  total_pages: number
}

export type RankingResponse = {
  success: boolean
  message?: string
  data?: RankingItem[]
  /** Present only when the request specified `page`. */
  pagination?: RankingPagination
}

export type RankingQueryParams = {
  scope: RankingScope
  period: RankingPeriod
  limit?: number
  start_date?: string
  end_date?: string
  username?: string
  include_models?: boolean
}
