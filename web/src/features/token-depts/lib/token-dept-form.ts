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

import type { TokenDept, TokenDeptPayload } from '../types'

// ============================================================================
// Form Schema
// ============================================================================

/**
 * The backend caps dept names at 100 chars (controller/token_dept.go), so the
 * form rejects longer input client-side rather than round-tripping an error.
 */
export const TOKEN_DEPT_NAME_MAX_LENGTH = 100

export function getTokenDeptFormSchema(t: TFunction) {
  return z
    .object({
      name: z
        .string()
        .min(1, t('Please enter a name'))
        .max(
          TOKEN_DEPT_NAME_MAX_LENGTH,
          t('Name must be {{max}} characters or fewer', {
            max: TOKEN_DEPT_NAME_MAX_LENGTH,
          })
        ),
      /** Budget in display currency; ignored when `unlimited_quota` is on. */
      quota_limit_dollars: z.number().optional(),
      unlimited_quota: z.boolean(),
      model_limits: z.array(z.string()),
      enabled: z.boolean(),
    })
    .superRefine((data, ctx) => {
      // A limited dept needs a positive budget: 0 is the backend's "unlimited"
      // sentinel, so saving 0 here would silently mean the opposite.
      if (!data.unlimited_quota) {
        const amount = data.quota_limit_dollars
        if (amount == null || amount <= 0) {
          ctx.addIssue({
            code: 'custom',
            path: ['quota_limit_dollars'],
            message: t('Please enter a quota greater than 0, or allow unlimited quota'),
          })
        }
      }
    })
}

export type TokenDeptFormValues = z.infer<
  ReturnType<typeof getTokenDeptFormSchema>
>

// ============================================================================
// Form <-> API mapping
// ============================================================================

export function getTokenDeptFormDefaults(
  dept?: TokenDept | null
): TokenDeptFormValues {
  if (!dept) {
    return {
      name: '',
      quota_limit_dollars: undefined,
      unlimited_quota: true,
      model_limits: [],
      enabled: true,
    }
  }

  const unlimited = dept.quota_limit === 0
  return {
    name: dept.name,
    // Leave the field empty for unlimited depts so enabling a limit starts blank
    // instead of pre-filling a misleading 0.
    quota_limit_dollars: unlimited
      ? undefined
      : quotaUnitsToDollars(dept.quota_limit),
    unlimited_quota: unlimited,
    model_limits: dept.model_limits
      ? dept.model_limits.split(',').filter(Boolean)
      : [],
    enabled: dept.status === 1,
  }
}

/**
 * Map form values onto the API payload.
 *
 * Two conversions matter:
 * - `quota_limit: 0` is how "unlimited" is expressed on the wire.
 * - `model_limits_enabled` is derived from whether any model was selected,
 *   mirroring the previous UI: an empty list always means "no restriction",
 *   never "restricted to nothing" (which would block every model).
 */
export function toTokenDeptPayload(
  values: TokenDeptFormValues
): TokenDeptPayload {
  const models = values.model_limits.filter(Boolean)
  return {
    name: values.name.trim(),
    quota_limit: values.unlimited_quota
      ? 0
      : parseQuotaFromDollars(values.quota_limit_dollars ?? 0),
    model_limits: models.join(','),
    model_limits_enabled: models.length > 0,
    status: values.enabled ? 1 : 0,
  }
}
