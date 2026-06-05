import { http } from '@/lib/http';
import type { ErrorListParams, ErrorListResponse } from '../types';

export async function listErrors(params: ErrorListParams): Promise<ErrorListResponse> {
  const search: Record<string, string> = {};

  search.channel_id = String(params.channel_id);
  if (params.source) search.source = params.source;
  if (params.start_time) {
    search.window_start = new Date(params.start_time * 1000).toISOString();
  }
  if (params.end_time) {
    search.window_end = new Date(params.end_time * 1000).toISOString();
  }
  if (params.page) search.page = String(params.page);
  if (params.page_size) search.page_size = String(params.page_size);

  const res = await http.get<{ success: boolean; data: ErrorListResponse }>('/errors', {
    params: search,
  });
  return res.data.data;
}
