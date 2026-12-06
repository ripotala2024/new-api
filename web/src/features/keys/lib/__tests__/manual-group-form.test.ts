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
import type { TFunction } from 'i18next'
import { describe, expect, test } from 'vitest'

import { apiKeySchema } from '../../types'
import {
  API_KEY_FORM_DEFAULT_VALUES,
  getApiKeyFormSchema,
  transformApiKeyToFormDefaults,
  transformFormDataToPayload,
} from '../api-key-form'

const t = ((key: string, options?: Record<string, unknown>) => {
  if (options?.max !== undefined) {
    return key.replace('{{max}}', String(options.max))
  }
  return key
}) as TFunction

/** Raw shape as the backend sends it: `groups` is a JSON string. */
const rawApiKey = {
  id: 1,
  name: 'test',
  key: 'sk-test',
  status: 1,
  remain_quota: 0,
  used_quota: 0,
  unlimited_quota: true,
  expired_time: -1,
  created_time: 1,
  accessed_time: 0,
  group: 'premium',
  auto_groups: null,
  cross_group_retry: false,
  groups: '["premium","standard","backup"]',
  smart_route_enabled: true,
  model_limits_enabled: false,
  model_limits: '',
  allow_ips: '',
  allow_user_quota_query: false,
  dept_id: 0,
  dept_name: '',
  rpm_limit: 0,
  channel_route_enabled: false,
  channel_route_id: 0,
  user_id: 0,
  username: null,
}

const formValues = (overrides: Record<string, unknown> = {}) => ({
  ...API_KEY_FORM_DEFAULT_VALUES,
  name: 'k',
  group: 'premium',
  ...overrides,
})

describe('parsing groups off the wire', () => {
  test('a JSON string is parsed into an ordered array', () => {
    const parsed = apiKeySchema.parse(rawApiKey)
    expect(parsed.groups).toEqual(['premium', 'standard', 'backup'])
    expect(parsed.smart_route_enabled).toBe(true)
  })

  test('an empty string means no multi-group routing', () => {
    const parsed = apiKeySchema.parse({ ...rawApiKey, groups: '' })
    expect(parsed.groups).toEqual([])
  })

  test('malformed JSON degrades to an empty list instead of throwing', () => {
    // A parse failure here would break the whole API keys table, not just the
    // routing column, so it must not propagate.
    const parsed = apiKeySchema.parse({ ...rawApiKey, groups: '{broken' })
    expect(parsed.groups).toEqual([])
  })

  test('a JSON value that is not an array degrades to an empty list', () => {
    const parsed = apiKeySchema.parse({ ...rawApiKey, groups: '"premium"' })
    expect(parsed.groups).toEqual([])
  })

  test('a missing field defaults to an empty list', () => {
    const { groups: _omitted, ...withoutGroups } = rawApiKey
    const parsed = apiKeySchema.parse(withoutGroups)
    expect(parsed.groups).toEqual([])
  })

  test('numeric booleans from the DB layer are coerced', () => {
    const parsed = apiKeySchema.parse({ ...rawApiKey, smart_route_enabled: 1 })
    expect(parsed.smart_route_enabled).toBe(true)
  })
})

describe('loading an existing key into the form', () => {
  test('stored routing groups and the switch are restored', () => {
    const defaults = transformApiKeyToFormDefaults(
      apiKeySchema.parse(rawApiKey)
    )
    expect(defaults.manual_groups).toEqual(['premium', 'standard', 'backup'])
    expect(defaults.smart_route_enabled).toBe(true)
  })

  test('groups that are no longer available are kept, not silently dropped', () => {
    // Filtering by currently-available groups would make an admin lose part of
    // a routing chain without being told. Keep them visible and removable.
    const defaults = transformApiKeyToFormDefaults(
      apiKeySchema.parse(rawApiKey),
      ['premium'],
      5
    )
    expect(defaults.manual_groups).toEqual(['premium', 'standard', 'backup'])
  })
})

describe('building the payload', () => {
  test('multiple groups are sent as a JSON string with the switch', () => {
    const payload = transformFormDataToPayload(
      formValues({
        manual_groups: ['premium', 'standard'],
        smart_route_enabled: true,
      })
    )
    expect(payload.groups).toBe('["premium","standard"]')
    expect(payload.smart_route_enabled).toBe(true)
  })

  test('order is preserved, since it is the routing priority', () => {
    const payload = transformFormDataToPayload(
      formValues({ manual_groups: ['premium', 'backup', 'standard'] })
    )
    expect(payload.groups).toBe('["premium","backup","standard"]')
  })

  test('a single group sends an empty string, not a one-element array', () => {
    // A one-element array would push the key into the multi-group routing path
    // in channel_select for no reason.
    const payload = transformFormDataToPayload(
      formValues({ manual_groups: ['premium'], smart_route_enabled: true })
    )
    expect(payload.groups).toBe('')
    expect(payload.smart_route_enabled).toBe(false)
  })

  test('the auto group clears the manual side entirely', () => {
    // The two features are mutually exclusive: leaving groups populated would
    // let NormalizeGroups rewrite `group` back from groups[0] and undo the
    // operator's switch to auto.
    const payload = transformFormDataToPayload(
      formValues({
        group: 'auto',
        manual_groups: ['premium', 'standard'],
        smart_route_enabled: true,
      })
    )
    expect(payload.groups).toBe('')
    expect(payload.smart_route_enabled).toBe(false)
  })

  test('the manual side does not leak into the auto fields', () => {
    const payload = transformFormDataToPayload(
      formValues({ manual_groups: ['premium', 'standard'] })
    )
    expect(payload.auto_groups).toEqual([])
    expect(payload.cross_group_retry).toBe(false)
  })
})

describe('validating the groups[0] === group invariant', () => {
  const schema = getApiKeyFormSchema(t, 5)

  test('a first entry matching the selected group passes', () => {
    const result = schema.safeParse(
      formValues({ manual_groups: ['premium', 'standard'] })
    )
    expect(result.success).toBe(true)
  })

  test('a first entry that differs from the selected group is rejected', () => {
    // Without this the backend rewrites `group` from groups[0] and the
    // operator's chosen group changes behind their back.
    const result = schema.safeParse(
      formValues({ manual_groups: ['standard', 'premium'] })
    )
    expect(result.success).toBe(false)
    expect(
      result.error?.issues.some((issue) =>
        issue.message.includes('first routing group must match')
      )
    ).toBe(true)
  })

  test('duplicates are rejected', () => {
    const result = schema.safeParse(
      formValues({ manual_groups: ['premium', 'premium'] })
    )
    expect(result.success).toBe(false)
    expect(
      result.error?.issues.some((issue) =>
        issue.message.includes('must not contain duplicates')
      )
    ).toBe(true)
  })

  test('an empty list is valid and means single-group routing', () => {
    const result = schema.safeParse(formValues({ manual_groups: [] }))
    expect(result.success).toBe(true)
  })

  test('the invariant is not enforced under the auto group', () => {
    // Under auto the manual list is cleared by toPayload anyway, so a stale
    // first entry must not block submission.
    const result = schema.safeParse(
      formValues({
        group: 'auto',
        auto_groups_mode: 'custom',
        auto_groups: ['premium'],
        manual_groups: ['standard', 'premium'],
      })
    )
    expect(result.success).toBe(true)
  })
})
