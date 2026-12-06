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

For commercial licensing, please contact support@quantumnous.com
*/
import { describe, expect, test } from 'vitest'

import {
  applyLocalFilters,
  buildRankingQueryParams,
  canQueryRanking,
  formatRangeDate,
  hasUsableCustomRange,
  EMPTY_LOCAL_FILTERS,
} from '../lib/query'
import type { RankingItem } from '../types'

const QUOTA_PER_UNIT = 500_000

const row = (overrides: Partial<RankingItem>): RankingItem =>
  ({
    id: 1,
    name: 'alpha',
    quota: 0,
    original_quota: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    cache_tokens: 0,
    cache_creation_tokens: 0,
    total_tokens: 0,
    request_count: 0,
    error_count: 0,
    error_rate: 0,
    avg_use_time: 0,
    retry_success_count: 0,
    retry_failed_count: 0,
    direct_error_count: 0,
    ...overrides,
  }) as RankingItem

describe('formatting dates for the backend', () => {
  test('emits local YYYY-MM-DD HH:mm:ss with zero padding', () => {
    expect(formatRangeDate(new Date(2026, 0, 5, 9, 7, 3))).toBe(
      '2026-01-05 09:07:03'
    )
  })

  test('does not convert to UTC', () => {
    // toISOString() would shift by the local offset and can land on the
    // previous or next day, silently querying the wrong window.
    const date = new Date(2026, 10, 5, 23, 30, 0)
    expect(formatRangeDate(date)).toBe('2026-11-05 23:30:00')
  })
})

describe('detecting a usable custom range', () => {
  test('a complete pair is usable', () => {
    expect(hasUsableCustomRange([new Date(), new Date()])).toBe(true)
  })

  test('an emptied picker is not usable even though [] is truthy', () => {
    // This is the bug guard: `[]` passes a naive truthiness check, and the
    // resulting param-less custom request degrades to "today" on the backend.
    expect(hasUsableCustomRange([] as never)).toBe(false)
  })

  test('a half-filled or null range is not usable', () => {
    expect(hasUsableCustomRange([new Date(), null])).toBe(false)
    expect(hasUsableCustomRange([null, new Date()])).toBe(false)
    expect(hasUsableCustomRange(null)).toBe(false)
    expect(hasUsableCustomRange(undefined)).toBe(false)
  })
})

describe('building query params', () => {
  const base = {
    scope: 'token' as const,
    period: 'today' as const,
    limit: 50,
    isAdmin: true,
  }

  test('carries scope, period and limit', () => {
    expect(buildRankingQueryParams(base)).toEqual({
      scope: 'token',
      period: 'today',
      limit: 50,
    })
  })

  test('a custom period contributes both date bounds', () => {
    const params = buildRankingQueryParams({
      ...base,
      period: 'custom',
      customRange: [
        new Date(2026, 0, 1, 0, 0, 0),
        new Date(2026, 0, 1, 23, 59, 59),
      ],
    })
    expect(params.start_date).toBe('2026-01-01 00:00:00')
    expect(params.end_date).toBe('2026-01-01 23:59:59')
  })

  test('a custom period with an unusable range omits the dates', () => {
    const params = buildRankingQueryParams({
      ...base,
      period: 'custom',
      customRange: [],
    } as never)
    expect(params.start_date).toBeUndefined()
    expect(params.end_date).toBeUndefined()
  })

  test('a non-custom period ignores any range still held in state', () => {
    const params = buildRankingQueryParams({
      ...base,
      period: 'week',
      customRange: [new Date(2026, 0, 1), new Date(2026, 0, 2)],
    })
    expect(params.start_date).toBeUndefined()
  })

  test('the username filter is sent for admins on supported scopes', () => {
    expect(
      buildRankingQueryParams({ ...base, username: ' alice ' }).username
    ).toBe('alice')
  })

  test('a non-admin never sends a username', () => {
    // The self endpoint hardcodes an empty username and scopes by user id, so
    // sending one would be dropped without any feedback.
    expect(
      buildRankingQueryParams({ ...base, isAdmin: false, username: 'alice' })
        .username
    ).toBeUndefined()
  })

  test('the user scope does not accept a username filter', () => {
    expect(
      buildRankingQueryParams({ ...base, scope: 'user', username: 'alice' })
        .username
    ).toBeUndefined()
  })

  test('a whitespace-only username is omitted rather than sent empty', () => {
    expect(
      buildRankingQueryParams({ ...base, username: '   ' }).username
    ).toBeUndefined()
  })
})

describe('local filters', () => {
  const rows = [
    row({
      id: 1,
      name: 'alpha',
      quota: 5 * QUOTA_PER_UNIT,
      request_count: 10,
      error_rate: 2,
    }),
    row({
      id: 2,
      name: 'beta',
      quota: 1 * QUOTA_PER_UNIT,
      request_count: 100,
      error_rate: 25,
    }),
    row({
      id: 3,
      name: 'Gamma',
      quota: 20 * QUOTA_PER_UNIT,
      request_count: 1,
      error_rate: 0,
    }),
  ]

  test('no filters keeps every row', () => {
    expect(
      applyLocalFilters(rows, EMPTY_LOCAL_FILTERS, QUOTA_PER_UNIT)
    ).toHaveLength(3)
  })

  test('the name filter is case-insensitive and matches substrings', () => {
    const result = applyLocalFilters(
      rows,
      { ...EMPTY_LOCAL_FILTERS, name: 'amm' },
      QUOTA_PER_UNIT
    )
    expect(result.map((r) => r.id)).toEqual([3])
  })

  test('the error-rate filter is strictly greater than the threshold', () => {
    const result = applyLocalFilters(
      rows,
      { ...EMPTY_LOCAL_FILTERS, minErrorRate: 20 },
      QUOTA_PER_UNIT
    )
    expect(result.map((r) => r.id)).toEqual([2])
  })

  test('the minimum spend is converted from display units into raw quota', () => {
    // Comparing the typed value against raw quota directly would be off by
    // quotaPerUnit and filter out nearly everything.
    const result = applyLocalFilters(
      rows,
      { ...EMPTY_LOCAL_FILTERS, minQuota: '5' },
      QUOTA_PER_UNIT
    )
    expect(result.map((r) => r.id)).toEqual([1, 3])
  })

  test('the minimum request count is inclusive', () => {
    const result = applyLocalFilters(
      rows,
      { ...EMPTY_LOCAL_FILTERS, minRequests: '10' },
      QUOTA_PER_UNIT
    )
    expect(result.map((r) => r.id)).toEqual([1, 2])
  })

  test('unparseable numeric filters are ignored instead of emptying the table', () => {
    const result = applyLocalFilters(
      rows,
      { ...EMPTY_LOCAL_FILTERS, minQuota: 'abc', minRequests: 'xyz' },
      QUOTA_PER_UNIT
    )
    expect(result).toHaveLength(3)
  })

  test('filters compose', () => {
    const result = applyLocalFilters(
      rows,
      { ...EMPTY_LOCAL_FILTERS, minQuota: '2', minRequests: '1' },
      QUOTA_PER_UNIT
    )
    expect(result.map((r) => r.id)).toEqual([1, 3])
  })
})

describe('guarding the query', () => {
  test('every preset period is queryable without a range', () => {
    for (const period of [
      'today',
      'week',
      'month',
      'last7',
      'last30',
      'last90',
      'last180',
      'all',
    ] as const) {
      expect(canQueryRanking(period, null)).toBe(true)
    }
  })

  test('a custom period with a complete range is queryable', () => {
    expect(canQueryRanking('custom', [new Date(), new Date()])).toBe(true)
  })

  test('a custom period with an emptied or partial range is blocked', () => {
    // Letting these through sends a custom request with no date params, and
    // the backend then silently answers with today's data.
    expect(canQueryRanking('custom', [] as never)).toBe(false)
    expect(canQueryRanking('custom', null)).toBe(false)
    expect(canQueryRanking('custom', [new Date(), null])).toBe(false)
    expect(canQueryRanking('custom', [null, new Date()])).toBe(false)
  })
})
