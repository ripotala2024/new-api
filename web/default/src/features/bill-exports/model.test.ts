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
import { describe, expect, it } from 'vitest'

import {
  billProgressPercent,
  buildBillExportRequest,
  compareBillDates,
  countInclusiveDays,
  currentBeijingMonth,
  defaultBillForm,
  formatFileSize,
  formatUnixTime,
  getBeijingDateParts,
  isCurrentBeijingMonth,
  isDownloadExpired,
  sameOriginDownloadUrl,
} from './model'

describe('Beijing billing dates', () => {
  it('uses the Beijing calendar around midnight', () => {
    expect(getBeijingDateParts(new Date('2026-11-24T16:30:00Z'))).toEqual({
      year: 2026,
      month: 11,
      day: 25,
    })
  })

  it('counts both boundary dates and rejects inverted ranges', () => {
    expect(countInclusiveDays('2026-11-01', '2026-11-01')).toBe(1)
    expect(countInclusiveDays('2026-11-01', '2026-11-30')).toBe(30)
    expect(countInclusiveDays('2026-02-01', '2026-03-01')).toBe(29)
    expect(countInclusiveDays('2026-11-02', '2026-11-01')).toBeNull()
    expect(countInclusiveDays('2026-02-31', '2026-03-01')).toBeNull()
  })

  it('recognizes the current Beijing month', () => {
    const now = new Date('2026-11-24T16:30:00Z')
    expect(currentBeijingMonth(now)).toEqual({
      startDate: '2026-11-01',
      endDate: '2026-11-30',
    })
    expect(isCurrentBeijingMonth('2026-11-01', '2026-11-30', now)).toBe(true)
    expect(isCurrentBeijingMonth('2026-11-01', '2026-11-25', now)).toBe(true)
    expect(isCurrentBeijingMonth('2026-10-01', '2026-10-31', now)).toBe(false)
    expect(isCurrentBeijingMonth('2026-10-31', '2026-11-01', now)).toBe(true)
  })

  it('uses the server-provided default dates', () => {
    expect(
      defaultBillForm({ start_date: '2026-10-01', end_date: '2026-10-31' })
    ).toMatchObject({ startDate: '2026-10-01', endDate: '2026-10-31' })
  })
})

describe('bill request validation', () => {
  it('omits empty optional scope and preserves explicit values', () => {
    expect(
      buildBillExportRequest({
        startDate: '2026-11-01',
        endDate: '2026-11-30',
        userId: ' 15 ',
        tokenId: '',
        group: ' vip ',
      }).request
    ).toEqual({
      start_date: '2026-11-01',
      end_date: '2026-11-30',
      user_id: 15,
      group: 'vip',
    })
  })

  it('rejects invalid dates and identifiers', () => {
    expect(
      buildBillExportRequest({
        startDate: '2026-11-30',
        endDate: '2026-11-01',
        userId: '',
        tokenId: '',
        group: '',
      }).error
    ).toBe('The end date must be on or after the start date')
    expect(
      buildBillExportRequest({
        startDate: '2026-11-01',
        endDate: '2026-11-30',
        userId: '0',
        tokenId: '',
        group: '',
      }).error
    ).toBe('Enter a valid user ID')
    expect(compareBillDates('2026-11-01', '2026-11-02')).toBe(-1)
  })
})

describe('bill presentation helpers', () => {
  it('formats progress, size, time, and download safety', () => {
    expect(billProgressPercent({ status: 'running', days_completed: 1, total_days: 4 })).toBe(25)
    expect(billProgressPercent({ status: 'succeeded', days_completed: 0, total_days: 0 })).toBe(100)
    expect(formatFileSize(1536)).toBe('1.5 KiB')
    expect(formatUnixTime(1_763_990_400)).toContain('2025-11-24')
    expect(isDownloadExpired(1_700_000_000, 1_763_990_400_000)).toBe(true)
    expect(sameOriginDownloadUrl('/api/bill/download/ticket')).toBe(
      '/api/bill/download/ticket'
    )
    expect(sameOriginDownloadUrl('https://evil.example/file')).toBeNull()
    expect(sameOriginDownloadUrl('//evil.example/file')).toBeNull()
    expect(sameOriginDownloadUrl('/\\evil.example/file')).toBeNull()
    expect(sameOriginDownloadUrl('/\n/evil.example/file')).toBeNull()
    expect(sameOriginDownloadUrl('relative/file')).toBeNull()
    expect(sameOriginDownloadUrl('/api/download?ticket=a//b')).toBe('/api/download?ticket=a//b')
  })
})
