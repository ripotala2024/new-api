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

/** Matches service.RenameTagPreview (service/tag_rename.go). */
export type RenameTagPreview = {
  old_name: string
  new_name: string
  /** False when validateTagRename would reject the pair. */
  name_valid: boolean
  /** True when TagUsableGroups already has the target key. */
  new_conflict: boolean
  affected_users: number
}

/** Matches service.RenameTagResult. */
export type RenameTagResult = {
  users: number
  option_updated: boolean
}

type ApiEnvelope<T> = {
  success: boolean
  message?: string
  data?: T
}

export async function previewRenameTag(input: {
  old_name: string
  new_name: string
}): Promise<RenameTagPreview> {
  const res = await api.get<ApiEnvelope<RenameTagPreview>>(
    '/api/tag/rename/preview',
    { params: input }
  )
  if (!res.data?.success || !res.data.data) {
    throw new Error(res.data?.message || 'preview failed')
  }
  return res.data.data
}

export async function renameTag(input: {
  old_name: string
  new_name: string
  dry_run?: boolean
}): Promise<RenameTagResult> {
  const res = await api.post<ApiEnvelope<RenameTagResult>>(
    '/api/tag/rename',
    input
  )
  if (!res.data?.success || !res.data.data) {
    throw new Error(res.data?.message || 'rename failed')
  }
  return res.data.data
}
