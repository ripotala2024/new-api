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
import {
  USERNAME_FILTER_SCOPES,
  type RankingItem,
  type RankingPeriod,
  type RankingQueryParams,
  type RankingScope,
} from '../types'

const pad2 = (value: number) => String(value).padStart(2, '0')

/**
 * Format a date the way `parseRankingDate` expects: `YYYY-MM-DD HH:mm:ss` in
 * local time.
 *
 * Must not use `toISOString()`: that converts to UTC, which shifts the window
 * by the local offset and silently returns the wrong day's data.
 */
export const formatRangeDate = (date: Date): string =>
  `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ` +
  `${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`

/**
 * Whether a custom range is usable.
 *
 * An emptied range picker hands back `[]`, which is truthy — testing the array
 * itself would let a `custom` request through with no date params, and the
 * backend then degrades to "today" (`parsePeriodToTimeRange`'s custom branch).
 * The page would show a custom window while displaying today's numbers.
 */
export function hasUsableCustomRange(
  range: [Date | null, Date | null] | null | undefined
): range is [Date, Date] {
  return (
    Array.isArray(range) &&
    range.length === 2 &&
    range[0] instanceof Date &&
    range[1] instanceof Date
  )
}

/**
 * Whether the current period/range combination is safe to query.
 *
 * A `custom` period with an unusable range must NOT be sent: the backend's
 * custom branch falls back to "today" when it receives no date params
 * (`parsePeriodToTimeRange`), so the page would display a custom window while
 * showing today's numbers — a silent wrong answer rather than an error.
 */
export function canQueryRanking(
  period: RankingPeriod,
  customRange: [Date | null, Date | null] | null | undefined
): boolean {
  return period !== 'custom' || hasUsableCustomRange(customRange)
}

type BuildParamsInput = {
  scope: RankingScope
  period: RankingPeriod
  limit: number
  customRange?: [Date | null, Date | null] | null
  username?: string
  isAdmin: boolean
}

/**
 * Build the query params shared by the table and the CSV export, so the two
 * never diverge in what they consider "the current filters".
 */
export function buildRankingQueryParams(
  input: BuildParamsInput
): RankingQueryParams {
  const params: RankingQueryParams = {
    scope: input.scope,
    period: input.period,
    limit: input.limit,
  }

  if (input.period === 'custom' && hasUsableCustomRange(input.customRange)) {
    params.start_date = formatRangeDate(input.customRange[0])
    params.end_date = formatRangeDate(input.customRange[1])
  }

  // Server-side rather than local filtering: local filtering can only narrow
  // the Top-N already returned, so a user who does not rank inside it yields
  // an empty result instead of their row.
  //
  // Admin-only: the self endpoint hardcodes an empty username, so sending it
  // there would be dropped without feedback.
  const username = input.username?.trim()
  if (
    input.isAdmin &&
    USERNAME_FILTER_SCOPES.includes(input.scope) &&
    username
  ) {
    params.username = username
  }

  return params
}

export type LocalFilters = {
  name: string
  /** Minimum error rate in percent; 0 disables the filter. */
  minErrorRate: number
  /** Minimum spend in display units; empty disables the filter. */
  minQuota: string
  /** Minimum request count; empty disables the filter. */
  minRequests: string
}

export const EMPTY_LOCAL_FILTERS: LocalFilters = {
  name: '',
  minErrorRate: 0,
  minQuota: '',
  minRequests: '',
}

/**
 * Narrow the fetched rows client-side.
 *
 * These are presentation filters over data already returned; they cannot pull
 * in rows outside the requested Top-N. The username filter is separate and
 * goes to the server for exactly that reason.
 */
export function applyLocalFilters(
  rows: RankingItem[],
  filters: LocalFilters,
  quotaPerUnit: number
): RankingItem[] {
  let result = rows

  const keyword = filters.name.trim().toLowerCase()
  if (keyword) {
    result = result.filter((row) =>
      (row.name ?? '').toLowerCase().includes(keyword)
    )
  }

  if (filters.minErrorRate > 0) {
    result = result.filter(
      (row) => (row.error_rate ?? 0) > filters.minErrorRate
    )
  }

  if (filters.minQuota.trim() !== '') {
    const threshold = Number.parseFloat(filters.minQuota)
    if (Number.isFinite(threshold)) {
      // The input is in display units while `quota` is raw; comparing them
      // directly would make the filter off by quotaPerUnit.
      const rawThreshold = threshold * quotaPerUnit
      result = result.filter((row) => (row.quota ?? 0) >= rawThreshold)
    }
  }

  if (filters.minRequests.trim() !== '') {
    const threshold = Number.parseInt(filters.minRequests, 10)
    if (Number.isFinite(threshold)) {
      result = result.filter((row) => (row.request_count ?? 0) >= threshold)
    }
  }

  return result
}
