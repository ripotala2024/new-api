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
import type { DiagnoseWarning } from '../types'

export type DiagnoseSeverity = 'critical' | 'warning' | 'info'

/**
 * Severity per warning type, matching the backend's intent in
 * controller/token_dept.go. Unknown types fall back to 'warning' so a new
 * backend warning surfaces instead of silently rendering as neutral.
 */
const SEVERITY_BY_TYPE: Record<string, DiagnoseSeverity> = {
  no_effective_models: 'critical',
  empty_intersection: 'critical',
  all_effective_models_unavailable: 'critical',
  token_model_exceeds_dept: 'warning',
  some_effective_models_unavailable: 'warning',
  dept_quota_exceeds_user: 'warning',
  token_quota_sum_exceeds_dept: 'warning',
  token_no_limit_but_dept_limited: 'info',
}

export function diagnoseSeverity(type: string): DiagnoseSeverity {
  return SEVERITY_BY_TYPE[type] ?? 'warning'
}

/** Badge variant per severity, using the shared UI vocabulary. */
export function severityBadgeVariant(
  severity: DiagnoseSeverity
): 'destructive' | 'secondary' | 'outline' {
  if (severity === 'critical') return 'destructive'
  if (severity === 'warning') return 'secondary'
  return 'outline'
}

/**
 * i18n key per warning type. Keys are the English source strings, matching the
 * project's i18n convention.
 */
const LABEL_BY_TYPE: Record<string, string> = {
  no_effective_models: 'Key has no usable models',
  empty_intersection: 'Key and dept model lists do not overlap',
  all_effective_models_unavailable:
    'All effective models are unavailable in the group',
  token_model_exceeds_dept: 'Key models exceed the dept limit',
  token_no_limit_but_dept_limited:
    'Key has no model limit and is constrained by the dept',
  some_effective_models_unavailable:
    'Some effective models are unavailable in the group',
  dept_quota_exceeds_user: 'Total dept quota exceeds the user quota',
  token_quota_sum_exceeds_dept: 'Key quota total exceeds the dept limit',
}

/**
 * Translation key for a warning type. Falls back to the raw type so an
 * unrecognized backend warning stays diagnosable rather than rendering blank.
 */
export function diagnoseLabelKey(type: string): string {
  return LABEL_BY_TYPE[type] ?? type
}

/**
 * Parse one `issues` entry from GET /api/token-dept/diagnose-all.
 *
 * That endpoint flattens warnings into strings, optionally appending models
 * after a colon (`"token_model_exceeds_dept:gpt-4,gpt-4o"`), whereas the
 * single-dept endpoint returns structured objects. This normalizes the flat
 * form so both can share one renderer.
 */
export function parseDiagnoseIssue(issue: string): DiagnoseWarning {
  const colonIdx = issue.indexOf(':')
  if (colonIdx > 0) {
    return {
      type: issue.slice(0, colonIdx),
      models: issue
        .slice(colonIdx + 1)
        .split(',')
        .filter(Boolean),
    }
  }
  return { type: issue, models: [] }
}
