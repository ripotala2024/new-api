import { api } from '@/lib/api'

// Backend response shape (matches service.RenameGroupPreview)
export type RenameGroupValidation = {
  old_exists: boolean
  new_conflict: boolean
  is_reserved: boolean
  name_format_valid: boolean
}

export type RenameGroupAffected = {
  tokens: number
  users: number
  channels: number
  abilities: number
  options: string[]
}

export type RenameGroupPreview = {
  old_name: string
  new_name: string
  validation: RenameGroupValidation
  affected: RenameGroupAffected
}

export type RenameGroupResult = {
  tokens: number
  users: number
  channels: number
  abilities: number
  options_updated: string[]
}

type ApiEnvelope<T> = {
  success: boolean
  message?: string
  data?: T
}

export async function previewRenameGroup(input: {
  old_name: string
  new_name: string
}): Promise<RenameGroupPreview> {
  const res = await api.get<ApiEnvelope<RenameGroupPreview>>(
    '/api/group/rename/preview',
    {
      params: input,
    }
  )
  if (!res.data?.success || !res.data.data) {
    throw new Error(res.data?.message || 'preview failed')
  }
  return res.data.data
}

export async function renameGroup(input: {
  old_name: string
  new_name: string
  dry_run?: boolean
}): Promise<RenameGroupResult> {
  const res = await api.post<ApiEnvelope<RenameGroupResult>>(
    '/api/group/rename',
    input
  )
  if (!res.data?.success || !res.data.data) {
    throw new Error(res.data?.message || 'rename failed')
  }
  return res.data.data
}
