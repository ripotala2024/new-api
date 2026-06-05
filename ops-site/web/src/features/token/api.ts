// ops-site/web/src/features/token/api.ts
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { TokenListResponse, TokenQueryParams } from './types';

const TOKENS_KEY = ['tokens'] as const;

async function fetchTokens(params: TokenQueryParams): Promise<TokenListResponse> {
  const qs = new URLSearchParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== null && v !== '') qs.set(k, String(v));
  });
  const res = await fetch(`/api/v1/tokens?${qs.toString()}`, { credentials: 'include' });
  if (!res.ok) throw new Error(`tokens list ${res.status}`);
  return res.json();
}

export function useTokenList(params: TokenQueryParams) {
  return useQuery({
    queryKey: [...TOKENS_KEY, params],
    queryFn: () => fetchTokens(params),
    staleTime: 30_000,
  });
}

async function postAction(id: number, action: 'disable' | 'enable'): Promise<void> {
  const res = await fetch(`/api/v1/tokens/${id}/${action}`, {
    method: 'POST',
    credentials: 'include',
  });
  if (!res.ok) throw new Error(`tokens ${action} ${res.status}`);
}

export function useDisableToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => postAction(id, 'disable'),
    onSuccess: () => qc.invalidateQueries({ queryKey: TOKENS_KEY }),
  });
}

export function useEnableToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => postAction(id, 'enable'),
    onSuccess: () => qc.invalidateQueries({ queryKey: TOKENS_KEY }),
  });
}

export function useUpdateQuota() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, quota }: { id: number; quota: number }) => {
      const res = await fetch(`/api/v1/tokens/${id}/quota`, {
        method: 'PUT',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ quota }),
      });
      if (!res.ok) throw new Error(`update quota ${res.status}`);
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: TOKENS_KEY }),
  });
}
