// web/src/features/channel/api.ts
import { http } from '@/lib/http'
import type { ChannelDetailResponse } from './types'

export async function getChannelDetail(id: number): Promise<ChannelDetailResponse> {
  const response = await http.get<{ success: boolean; data: ChannelDetailResponse }>(
    `/channels/${id}/detail`,
  )
  return response.data.data
}
