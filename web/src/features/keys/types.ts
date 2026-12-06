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
import { z } from 'zod'

// ============================================================================
// API Key Schema & Types
// ============================================================================

export const apiKeySchema = z.object({
  id: z.number(),
  name: z.string(),
  key: z.string(),
  status: z.number(), // 1: enabled, 2: disabled, 3: expired, 4: exhausted
  remain_quota: z.number(),
  used_quota: z.number(),
  unlimited_quota: z.boolean(),
  expired_time: z.number(), // -1 for never expires
  created_time: z.number(),
  accessed_time: z.number(),
  group: z.string().nullish().default(''),
  auto_groups: z.array(z.string()).nullish().default(null),
  cross_group_retry: z
    .preprocess((v) => {
      if (v === 1) return true
      if (v === 0) return false
      return v
    }, z.boolean())
    .optional()
    .default(false),
  // ----- 手动多分组路由（我方定开，与上游的 auto_groups 并存但互斥） -----
  // `groups` 是有序候选，顺序即路由优先级；后端 `NormalizeGroups()` 维持
  // 不变式 groups[0] == group，提交时前端必须同步 group，否则后端会用
  // groups[0] 反向覆盖 group，用户看到的主分组被静默改掉。
  // 后端以 JSON 字符串存储，列表接口回传的也是字符串，故需 preprocess 解析。
  groups: z
    .preprocess((v) => {
      if (typeof v !== 'string') return v
      if (v === '') return []
      try {
        const parsed = JSON.parse(v)
        return Array.isArray(parsed) ? parsed : []
      } catch {
        return []
      }
    }, z.array(z.string()))
    .nullish()
    .default([]),
  // 仅当 groups 长度 > 1 时才有行为意义：true=组内渠道耗尽后跨到下一个支持该
  // 模型的分组降级重试；false=锁定首个匹配分组，组内耗尽即返回错误。
  smart_route_enabled: z
    .preprocess((v) => {
      if (v === 1) return true
      if (v === 0) return false
      return v
    }, z.boolean())
    .optional()
    .default(false),
  model_limits_enabled: z.boolean(),
  model_limits: z.string().nullish().default(''),
  allow_ips: z.string().nullish().default(''),
  allow_user_quota_query: z.boolean().optional().default(false),
  trace_disabled: z.boolean().optional(),
  // ----- 令牌部门（号池）-----
  // 0 表示未归属任何部门。dept_name 由后端按 dept_id 回填（gorm:"-"），
  // 部门被删除时可能为空，此时回退显示"无部门"。
  dept_id: z.number().int().nonnegative().optional().default(0),
  dept_name: z.string().nullish().default(''),
  // ----- 管理员策略字段（仅管理员可见/可改） -----
  rpm_limit: z.number().int().nonnegative().optional().default(0),
  channel_route_enabled: z.boolean().optional().default(false),
  channel_route_id: z.number().int().nonnegative().optional().default(0),
  // ----- 管理员"所有令牌"视图字段（后端在 admin 接口下才填充） -----
  user_id: z.number().int().optional().default(0),
  username: z.string().nullish().default(''),
})

export type ApiKey = z.infer<typeof apiKeySchema>

// ============================================================================
// API Request/Response Types
// ============================================================================

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface GetApiKeysParams {
  p?: number
  size?: number
}

export interface GetApiKeysResponse {
  success: boolean
  message?: string
  data?: {
    items: ApiKey[]
    total: number
    page: number
    page_size: number
  }
}

export interface SearchApiKeysParams {
  keyword?: string
  token?: string
  p?: number
  size?: number
}

export interface ApiKeyFormData {
  name: string
  remain_quota: number
  expired_time: number
  unlimited_quota: boolean
  model_limits_enabled: boolean
  model_limits: string
  allow_ips: string
  allow_user_quota_query: boolean
  trace_disabled?: boolean
  group: string
  auto_groups: string[]
  cross_group_retry: boolean
  // 手动多分组：有序候选的 JSON 字符串 + 跨组降级开关。
  // 与 auto_groups/cross_group_retry 互斥（后端按 group == "auto" 分流）。
  // 注意方向差异：**提交**时 groups 是 JSON 字符串（本类型即提交载荷），
  // 而**读取**时 ApiKeySchema 的 preprocess 会把它解析成 string[]。
  groups: string
  smart_route_enabled: boolean
  // 0 = 不归属任何部门。后端把缺失的 dept_id 视为“保留原值”，故总是显式回传。
  dept_id: number
  // 管理员策略字段（普通用户提交时这些字段会被后端清零，前端只在管理员视角下展示/写入）
  rpm_limit?: number
  channel_route_enabled?: boolean
  channel_route_id?: number
}

export interface TokenAutoGroupsConfig {
  groups: string[]
  max_count: number
}

// ============================================================================
// Dialog Types
// ============================================================================

/** 余额调整方向。后端只接受这两个值（`controller/token.go` 的 `parseTokenQuotaAdjustDelta`）。 */
export type AdjustApiKeyQuotaMode = 'add' | 'subtract'

export type AdjustApiKeyQuotaRequest = {
  mode: AdjustApiKeyQuotaMode
  /** quota 原始单位的正数；方向由 `mode` 表达，后端对 <= 0 直接拒绝。 */
  value: number
  remark?: string
}

export type AdjustApiKeyQuotaResult = {
  /** 调整后的余额。 */
  remain_quota: number
  /** 调整前的余额，由后端在同一次操作里读取，可直接用于「X → Y」提示。 */
  before: number
  /** 实际落库的增量，`subtract` 时为负数。 */
  delta: number
}

export type ApiKeysDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'batch-delete'
  | 'cc-switch'
  | 'adjust-quota'
