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

import type { RankingQueryParams, RankingResponse } from './types'

/** Raised when the backend's concurrency gate rejects the query (HTTP 429). */
export class RankingBusyError extends Error {
  constructor() {
    super('ranking query is busy')
    this.name = 'RankingBusyError'
  }
}

function isBusyResponse(error: unknown): boolean {
  const status = (error as { response?: { status?: number } })?.response?.status
  return status === 429
}

/**
 * Fetch one page of consumption rankings.
 *
 * `useAdminEndpoint` picks between the cross-user admin board and the caller's
 * own data. The self endpoint ignores `username` entirely, so callers must not
 * rely on it there.
 *
 * The backend guards both endpoints with a semaphore of `RankingMaxConcurrent`
 * and answers HTTP 429 when it is full. That is a transient, retryable state
 * rather than a failure of the query, so it surfaces as a dedicated error type
 * the UI can render as "busy, try again" instead of a generic error.
 */
export async function getConsumptionRanking(
  params: RankingQueryParams,
  useAdminEndpoint: boolean
): Promise<RankingResponse> {
  try {
    const res = await api.get(
      useAdminEndpoint ? '/api/log/ranking' : '/api/log/self/ranking',
      { params }
    )
    return res.data
  } catch (error) {
    if (isBusyResponse(error)) throw new RankingBusyError()
    throw error
  }
}

/**
 * Download the CSV export for the current filters.
 *
 * Deliberately does not forward `limit`: the backend exports every aggregated
 * row under the active filters (`limit=0`), so passing the page's Top-N value
 * would be misleading — the file is not truncated to it.
 *
 * Returns the raw blob; the caller owns the download. The response carries a
 * UTF-8 BOM so Excel renders non-ASCII headers correctly.
 */
export async function exportConsumptionRankingCsv(
  params: Omit<RankingQueryParams, 'limit' | 'include_models'>
): Promise<Blob> {
  try {
    const res = await api.get('/api/log/ranking/export', {
      params,
      responseType: 'blob',
    })
    return res.data as Blob
  } catch (error) {
    if (isBusyResponse(error)) throw new RankingBusyError()
    throw error
  }
}
