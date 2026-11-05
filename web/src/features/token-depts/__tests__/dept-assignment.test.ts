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
import { beforeEach, describe, expect, test, vi } from 'vitest'

import {
  API_KEY_FORM_DEFAULT_VALUES,
  transformApiKeyToFormDefaults,
  transformFormDataToPayload,
} from '@/features/keys/lib/api-key-form'
import type { ApiKey } from '@/features/keys/types'

const apiGet = vi.hoisted(() => vi.fn())
vi.mock('@/lib/api', () => ({ api: { get: apiGet } }))

const { getAllUserTokenDepts } = await import('../api')

/** A key whose only interesting property is its dept binding. */
function keyWithDept(deptId: number, deptName = ''): ApiKey {
  return {
    id: 7,
    name: 'k',
    key: '',
    status: 1,
    remain_quota: 0,
    used_quota: 0,
    unlimited_quota: true,
    expired_time: -1,
    created_time: 1,
    accessed_time: 0,
    group: 'default',
    auto_groups: [],
    cross_group_retry: false,
    model_limits_enabled: false,
    model_limits: '',
    allow_ips: '',
    allow_user_quota_query: true,
    dept_id: deptId,
    dept_name: deptName,
  } as unknown as ApiKey
}

describe('key form dept binding', () => {
  // The backend treats an ABSENT dept_id as "keep the current dept", so the
  // form must always emit the field — otherwise reassigning silently no-ops.
  test('always emits dept_id so a reassignment actually takes effect', () => {
    const payload = transformFormDataToPayload({
      ...API_KEY_FORM_DEFAULT_VALUES,
      dept_id: 4,
    })
    expect(payload).toHaveProperty('dept_id')
    expect(payload.dept_id).toBe(4)
  })

  // 0 is the wire value for "no dept"; it must survive as an explicit 0 rather
  // than being dropped, since dropping it would mean "keep current dept".
  test('keeps an explicit 0 to express unassignment', () => {
    const payload = transformFormDataToPayload({
      ...API_KEY_FORM_DEFAULT_VALUES,
      dept_id: 0,
    })
    expect(payload.dept_id).toBe(0)
  })

  test('normalizes non-integer or negative input to a safe id', () => {
    expect(
      transformFormDataToPayload({
        ...API_KEY_FORM_DEFAULT_VALUES,
        dept_id: 3.7,
      }).dept_id
    ).toBe(3)
    expect(
      transformFormDataToPayload({
        ...API_KEY_FORM_DEFAULT_VALUES,
        dept_id: -5,
      }).dept_id
    ).toBe(0)
  })

  test('round-trips an existing binding back into the form', () => {
    expect(transformApiKeyToFormDefaults(keyWithDept(9, 'ops')).dept_id).toBe(9)
    expect(transformApiKeyToFormDefaults(keyWithDept(0)).dept_id).toBe(0)
  })
})

describe('getAllUserTokenDepts', () => {
  beforeEach(() => apiGet.mockReset())

  const page = (items: unknown[], total: number) => ({
    data: { success: true, data: { items, total } },
  })

  // The server clamps page_size to 100 (common/page_info.go), so a single
  // large-page request truncates. Anyone past 100 depts must still be listed.
  test('follows pagination past the server-side page_size clamp', async () => {
    const first = Array.from({ length: 100 }, (_, i) => ({ id: i + 1 }))
    const second = [{ id: 101 }, { id: 102 }]
    apiGet
      .mockResolvedValueOnce(page(first, 102))
      .mockResolvedValueOnce(page(second, 102))

    const depts = await getAllUserTokenDepts()

    expect(depts).toHaveLength(102)
    expect(depts.at(-1)).toMatchObject({ id: 102 })
    expect(apiGet).toHaveBeenCalledTimes(2)
    expect(apiGet.mock.calls[0][1]).toMatchObject({
      params: { p: 1, page_size: 100 },
    })
    expect(apiGet.mock.calls[1][1]).toMatchObject({
      params: { p: 2, page_size: 100 },
    })
  })

  test('stops after one request when the first page covers the total', async () => {
    apiGet.mockResolvedValueOnce(page([{ id: 1 }, { id: 2 }], 2))
    await expect(getAllUserTokenDepts()).resolves.toHaveLength(2)
    expect(apiGet).toHaveBeenCalledTimes(1)
  })

  // An empty page must break the loop even if `total` over-reports, or the
  // caller would spin until the page cap.
  test('stops on an empty page when total over-reports', async () => {
    apiGet
      .mockResolvedValueOnce(page([{ id: 1 }], 999))
      .mockResolvedValueOnce(page([], 999))

    await expect(getAllUserTokenDepts()).resolves.toHaveLength(1)
    expect(apiGet).toHaveBeenCalledTimes(2)
  })

  test('surfaces a server-reported failure instead of returning partial data', async () => {
    apiGet.mockResolvedValueOnce({
      data: { success: false, message: 'dept db error' },
    })
    await expect(getAllUserTokenDepts()).rejects.toThrow('dept db error')
  })
})
