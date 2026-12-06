import { afterEach, describe, expect, it, vi } from 'vitest'

import { hasVerifiedUpstreamUsage } from '../format'
import { getDefaultTimeRange, pinDefaultCommonLogRange } from '../utils'

afterEach(() => vi.useRealTimers())

describe('private main log migration compatibility', () => {
  it('defaults to the last hour rather than scanning from midnight', () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    const now = new Date('2026-12-06T18:30:00Z')
    vi.setSystemTime(now)
    expect(getDefaultTimeRange()).toEqual({
      start: new Date('2026-12-06T17:30:00Z'),
      end: now,
    })
  })

  it('requires successful verified upstream evidence, not a local estimate', () => {
    expect(hasVerifiedUpstreamUsage(null)).toBe(false)
    expect(hasVerifiedUpstreamUsage({})).toBe(false)
    expect(hasVerifiedUpstreamUsage({
      admin_info: { usage_backfill: { status: 'success' } },
    })).toBe(false)
    expect(hasVerifiedUpstreamUsage({
      admin_info: {
        usage_backfill: { status: 'success', upstream_stream_status: 'ok' },
        local_count_tokens: true,
      },
    })).toBe(false)
    expect(hasVerifiedUpstreamUsage({
      admin_info: {
        usage_backfill: { status: 'failed', usage_recovered_from_upstream: true },
      },
    })).toBe(false)
    expect(hasVerifiedUpstreamUsage({
      admin_info: {
        usage_backfill: { status: 'success', upstream_stream_status: 'ok' },
      },
    })).toBe(true)
    expect(hasVerifiedUpstreamUsage({
      admin_info: {
        usage_backfill: { status: 'success', usage_recovered_from_upstream: true },
      },
    })).toBe(true)
    expect(hasVerifiedUpstreamUsage({
      admin_info: { usage_lookup_recovery: { usage: { prompt_tokens: 12 } } },
    })).toBe(false)
  })
})

it('pins a missing range once and preserves explicit timestamps on later pages', () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  const now = new Date('2026-12-06T18:30:00Z')
  vi.setSystemTime(now)
  const pinned = pinDefaultCommonLogRange({})
  expect(pinned).toEqual({
    startTime: now.getTime() - 3600_000,
    endTime: now.getTime(),
  })
  vi.setSystemTime(new Date('2026-12-06T18:35:00Z'))
  expect(pinDefaultCommonLogRange(pinned ?? {})).toBeUndefined()
  expect(pinDefaultCommonLogRange({ startTime: now.getTime() })).toBeUndefined()
  expect(pinDefaultCommonLogRange({ endTime: now.getTime() })).toBeUndefined()
})
