import type { TraceQueryResponse } from './types';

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
