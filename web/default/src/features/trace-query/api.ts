import type { TraceQueryResponse, TraceListParams } from './types';

export async function fetchTraces(
  tokenId: string,
  sessionId: string,
  limit: number = 100
): Promise<TraceQueryResponse> {
  const response = await fetch(
    `/api/traces/${tokenId}/${sessionId}?limit=${limit}`
  );

  if (!response.ok) {
    const errorData = await response.json().catch(() => ({}));
    throw new Error(errorData.error || 'Failed to fetch traces');
  }

  return response.json();
}

export async function fetchTraceList(params: TraceListParams): Promise<TraceQueryResponse> {
  const query = new URLSearchParams();

  if (params.token_id) query.append('token_id', String(params.token_id));
  if (params.token_name) query.append('token_name', params.token_name);
  if (params.token_key) query.append('token_key', params.token_key);
  if (params.session_id) query.append('session_id', params.session_id);
  if (params.start_time) query.append('start_time', String(params.start_time));
  if (params.end_time) query.append('end_time', String(params.end_time));
  if (params.limit) query.append('limit', String(params.limit));

  const response = await fetch(`/api/traces?${query.toString()}`);

  if (!response.ok) {
    const errorData = await response.json().catch(() => ({}));
    throw new Error(errorData.message || 'Failed to fetch trace list');
  }

  return response.json();
}

export function getDownloadUrl(fullPath: string): string {
  return `/api/traces/download?file=${encodeURIComponent(fullPath)}`;
}
