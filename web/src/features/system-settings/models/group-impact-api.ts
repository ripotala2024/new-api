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

/**
 * How a group is assumed to stop being available. The two differ in
 * consequence and reversibility, so the dialog's copy AND whether it calls the
 * backend both branch on this (service/group_impact.go:12-25):
 *   - 'delete'   irreversible, removed from GroupRatio *and* UserUsableGroups
 *   - 'unselect' reversible, only hidden from user selection
 */
export const GROUP_IMPACT_DELETE = 'delete'
export const GROUP_IMPACT_UNSELECT = 'unselect'

export type GroupImpactKind =
  | typeof GROUP_IMPACT_DELETE
  | typeof GROUP_IMPACT_UNSELECT

/**
 * Per-token consequence buckets. Deliberately NOT merged into one total:
 * the outcomes differ enough that one number would mislead the admin
 * (service/group_impact.go:27-36).
 */
export const BUCKET_REMAIN_OTHERS = 'remain_others'
export const BUCKET_BECOME_EMPTY = 'become_empty'
export const BUCKET_HEAD_BROKEN = 'head_broken'

export type GroupImpactToken = {
  id: number
  name: string
  user_id: number
  username: string
  bucket: string
}

export type GroupImpact = {
  group_name: string
  kind: GroupImpactKind
  tokens: number
  tokens_remain_others: number
  tokens_become_empty: number
  tokens_head_broken: number
  users: number
  options: string[]
  /**
   * Only the heavy buckets, capped at 200 server-side
   * (service/group_impact.go:39). `critical_truncated` reports the cap.
   */
  critical: GroupImpactToken[]
  critical_truncated: boolean
}

export type GroupDeleteResult = {
  tokens: number
  tokens_became_empty: number
  users: number
  options_updated: string[]
}

type ApiEnvelope<T> = {
  success: boolean
  message?: string
  data?: T
}

export async function getGroupImpact(input: {
  group_name: string
  kind: GroupImpactKind
}): Promise<GroupImpact> {
  const res = await api.get<ApiEnvelope<GroupImpact>>('/api/group/impact', {
    params: input,
  })
  if (!res.data?.success || !res.data.data) {
    throw new Error(res.data?.message || 'failed to analyze group impact')
  }
  return res.data.data
}

export async function deleteGroup(input: {
  group_name: string
  dry_run?: boolean
}): Promise<GroupDeleteResult> {
  const res = await api.post<ApiEnvelope<GroupDeleteResult>>(
    '/api/group/delete',
    input
  )
  if (!res.data?.success || !res.data.data) {
    throw new Error(res.data?.message || 'failed to delete group')
  }
  return res.data.data
}
