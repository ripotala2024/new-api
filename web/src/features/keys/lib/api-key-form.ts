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
import { z } from 'zod'

import { parseQuotaFromDollars, quotaUnitsToDollars } from '@/lib/format'

import { DEFAULT_GROUP } from '../constants'
import type { ApiKey, ApiKeyFormData } from '../types'

// ============================================================================
// Form Schema
// ============================================================================

export function getApiKeyFormSchema(t: TFunction, maxAutoGroups = 5) {
  const autoGroupLimit =
    Number.isInteger(maxAutoGroups) && maxAutoGroups > 0 ? maxAutoGroups : 5

  return z
    .object({
      name: z.string().min(1, t('Please enter a name')),
      remain_quota_dollars: z.number().optional(),
      expired_time: z.date().nullable(),
      unlimited_quota: z.boolean(),
      model_limits: z.array(z.string()),
      allow_ips: z.string().optional(),
      allow_user_quota_query: z.boolean(),
      trace_disabled: z.boolean().optional(),
      group: z.string().optional(),
      auto_groups_mode: z.enum(['inherit', 'custom']),
      auto_groups: z.array(z.string()),
      cross_group_retry: z.boolean().optional(),
      // 手动多分组（group != 'auto' 时生效）。与上面的 auto_groups 系列互斥，
      // 由 toPayload 按 group 的取值二选一地清零另一侧。
      manual_groups: z.array(z.string()),
      smart_route_enabled: z.boolean().optional(),
      // 0 = 不归属任何部门。必须始终随表单回传：后端把缺失的 dept_id 当作
      // “保留原值”，所以漏传不会清空归属，但传了才能真正改派。
      dept_id: z.number().int().nonnegative(),
      tokenCount: z.number().min(1).optional(),
      // ----- 管理员策略字段（仅管理员视角填写）-----
      rpm_limit: z.number().int().min(0).optional(),
      channel_route_enabled: z.boolean().optional(),
      channel_route_id: z.number().int().min(0).optional(),
    })
    .superRefine((data, ctx) => {
      if (data.group === 'auto') {
        if (
          data.auto_groups_mode === 'custom' &&
          data.auto_groups.length === 0
        ) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t(
              'Select at least one Auto group or restore global Auto.'
            ),
          })
        }

        if (data.auto_groups.length > autoGroupLimit) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t('Select at most {{max}} Auto groups', {
              max: autoGroupLimit,
            }),
          })
        }

        if (new Set(data.auto_groups).size !== data.auto_groups.length) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t('Auto groups must not contain duplicates'),
          })
        }
      } else if (data.manual_groups.length > 0) {
        // 手动多分组只在非 auto 下校验。空列表是合法的（表示单分组路由，
        // 由 group 字段独自决定），所以这里不强制至少一项。
        if (new Set(data.manual_groups).size !== data.manual_groups.length) {
          ctx.addIssue({
            code: 'custom',
            path: ['manual_groups'],
            message: t('Routing groups must not contain duplicates'),
          })
        }

        // 不变式 groups[0] == group（后端 NormalizeGroups 会强制）：首位不符时
        // 后端会反向改写 group，用户选的主分组被静默替换。这里拦在提交前。
        if (data.group && data.manual_groups[0] !== data.group) {
          ctx.addIssue({
            code: 'custom',
            path: ['manual_groups'],
            message: t(
              'The first routing group must match the selected group.'
            ),
          })
        }
      }

      if (data.unlimited_quota) {
        return
      }

      if (
        data.remain_quota_dollars === undefined ||
        data.remain_quota_dollars < 0
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['remain_quota_dollars'],
          message: t('Quota must be zero or greater'),
        })
      }
    })
}

export type ApiKeyFormValues = z.infer<ReturnType<typeof getApiKeyFormSchema>>

// ============================================================================
// Form Defaults
// ============================================================================

export const API_KEY_FORM_DEFAULT_VALUES: ApiKeyFormValues = {
  name: '',
  remain_quota_dollars: 10,
  expired_time: null,
  unlimited_quota: true,
  model_limits: [],
  allow_ips: '',
  allow_user_quota_query: true,
  trace_disabled: false,
  group: DEFAULT_GROUP,
  auto_groups_mode: 'inherit',
  auto_groups: [],
  cross_group_retry: true,
  manual_groups: [],
  // 默认关：开启会让请求在组内耗尽后跨组降级，是路由行为变更，
  // 应由操作者显式选择（与后端 `SmartRouteEnabled` 的零值一致）。
  smart_route_enabled: false,
  dept_id: 0,
  tokenCount: 1,
  rpm_limit: 0,
  channel_route_enabled: false,
  channel_route_id: 0,
}

export function getApiKeyFormDefaultValues(
  defaultUseAutoGroup: boolean
): ApiKeyFormValues {
  return {
    ...API_KEY_FORM_DEFAULT_VALUES,
    group: defaultUseAutoGroup ? 'auto' : DEFAULT_GROUP,
    auto_groups_mode: 'inherit',
    auto_groups: [],
    cross_group_retry: defaultUseAutoGroup,
    manual_groups: [],
    smart_route_enabled: false,
  }
}

// ============================================================================
// Form Data Transformation
// ============================================================================

/**
 * Transform form data to API payload
 */
export function transformFormDataToPayload(
  data: ApiKeyFormValues
): ApiKeyFormData {
  return {
    name: data.name,
    remain_quota: data.unlimited_quota
      ? 0
      : parseQuotaFromDollars(data.remain_quota_dollars || 0),
    expired_time: data.expired_time
      ? Math.floor(data.expired_time.getTime() / 1000)
      : -1,
    unlimited_quota: data.unlimited_quota,
    model_limits_enabled: data.model_limits.length > 0,
    model_limits: data.model_limits.join(','),
    allow_ips: data.allow_ips || '',
    allow_user_quota_query: data.allow_user_quota_query,
    trace_disabled: !!data.trace_disabled,
    group: data.group || '',
    auto_groups:
      data.group === 'auto' && data.auto_groups_mode === 'custom'
        ? data.auto_groups
        : [],
    cross_group_retry: data.group === 'auto' ? !!data.cross_group_retry : false,
    // 手动多分组与 auto 互斥：auto 下清空 groups，否则后端 NormalizeGroups 会
    // 把 groups[0] 写回 group，把刚选的 'auto' 覆盖掉。
    // 后端按 JSON 字符串接收（`model.Token.Groups`），单分组时发空串表示不启用
    // 多分组路由，而不是发 ["x"] —— 后者会让该令牌进入多分组代码路径。
    groups:
      data.group !== 'auto' && data.manual_groups.length > 1
        ? JSON.stringify(data.manual_groups)
        : '',
    // 只有多于一个分组时这个开关才有行为意义，单分组下一律发 false，
    // 避免留下与 groups 不一致的脏状态。
    smart_route_enabled:
      data.group !== 'auto' && data.manual_groups.length > 1
        ? !!data.smart_route_enabled
        : false,
    dept_id: Math.max(0, Math.floor(data.dept_id ?? 0)),
    rpm_limit: Math.max(0, Math.floor(data.rpm_limit ?? 0)),
    channel_route_enabled: !!data.channel_route_enabled,
    // 当未启用绑定时强制 0，避免脏 ID 上送被后端拒绝
    channel_route_id: data.channel_route_enabled
      ? Math.max(0, Math.floor(data.channel_route_id ?? 0))
      : 0,
  }
}

/**
 * Transform API key data to form defaults
 */
export function transformApiKeyToFormDefaults(
  apiKey: ApiKey,
  availableAutoGroups: string[] = [],
  maxAutoGroups = 5
): ApiKeyFormValues {
  const availableSet = new Set(availableAutoGroups)
  const storedAutoGroups = apiKey.auto_groups ?? []
  const autoGroups = storedAutoGroups
    .filter((group) => availableSet.has(group))
    .slice(0, Math.max(0, maxAutoGroups))
  const autoGroupsMode = storedAutoGroups.length > 0 ? 'custom' : 'inherit'

  // `apiKey.groups` 经 apiKeySchema 的 preprocess 已是 string[]（后端存的是
  // JSON 字符串）。旧数据可能整个字段缺失，故仍要兜一次。
  const manualGroups = apiKey.groups ?? []

  return {
    name: apiKey.name,
    remain_quota_dollars: apiKey.unlimited_quota
      ? 0
      : quotaUnitsToDollars(apiKey.remain_quota),
    expired_time:
      apiKey.expired_time > 0 ? new Date(apiKey.expired_time * 1000) : null,
    unlimited_quota: apiKey.unlimited_quota,
    model_limits: apiKey.model_limits
      ? apiKey.model_limits.split(',').filter(Boolean)
      : [],
    allow_ips: apiKey.allow_ips || '',
    allow_user_quota_query: !!apiKey.allow_user_quota_query,
    trace_disabled: !!apiKey.trace_disabled,
    group: apiKey.group || DEFAULT_GROUP,
    auto_groups_mode: autoGroupsMode,
    auto_groups: autoGroups,
    cross_group_retry: !!apiKey.cross_group_retry,
    // zod 已把后端的 JSON 字符串解析成数组（见 types.ts 的 preprocess）。
    // 不按可用分组过滤：手动多分组里的分组可能已被管理员下线，过滤掉会让
    // 操作者在不知情的情况下丢掉一段路由配置；保留原值让其可见、可手动删。
    manual_groups: manualGroups,
    smart_route_enabled: !!apiKey.smart_route_enabled,
    dept_id: apiKey.dept_id ?? 0,
    tokenCount: 1,
    rpm_limit: apiKey.rpm_limit ?? 0,
    channel_route_enabled: !!apiKey.channel_route_enabled,
    channel_route_id: apiKey.channel_route_id ?? 0,
  }
}
