import type { TraceQueryResponse, TraceListParams } from './types';

export async function fetchTraces(params: TraceListParams): Promise<TraceQueryResponse> {
  const query = new URLSearchParams();

  if (params.token_id) query.append('token_id', params.token_id.toString());
  if (params.token_name) query.append('token_name', params.token_name);
  if (params.token_key) query.append('token_key', params.token_key);
  if (params.session_id) query.append('session_id', params.session_id);
  if (params.start_time) query.append('start_time', params.start_time.toString());
  if (params.end_time) query.append('end_time', params.end_time.toString());
  if (params.limit) query.append('limit', params.limit.toString());

  const response = await fetch(`/api/traces?${query.toString()}`);

  if (!response.ok) {
    throw new Error('Failed to fetch traces');
  }

  return response.json();
}

export function getDownloadUrl(objectPath: string): string {
  return `/api/trace/download?path=${encodeURIComponent(objectPath)}`;
}
