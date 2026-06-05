// ops-site/web/src/features/token/api.ts
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { TokenDTO, TokenListResponse, TokenQueryParams, WriteResponse } from './types';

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

async function parseWriteResponse(res: Response, action: string): Promise<WriteResponse> {
  if (!res.ok) {
    let detail = '';
    try {
      const body = await res.json();
      detail = body?.message ?? '';
    } catch {
      // ignore JSON parse error
    }
    throw new Error(detail ? `${action}: ${detail}` : `${action} ${res.status}`);
  }
  return res.json();
}

async function postAction(id: number, action: 'disable' | 'enable'): Promise<WriteResponse> {
  const res = await fetch(`/api/v1/tokens/${id}/${action}`, {
    method: 'POST',
    credentials: 'include',
  });
  return parseWriteResponse(res, action);
}

// patchListCaches 在所有以 TOKENS_KEY 开头的 useQuery 缓存中
// 把 id 行的指定字段就地替换。比 invalidateQueries 节省一次往返。
function patchListCaches(
  qc: ReturnType<typeof useQueryClient>,
  id: number,
  patch: Partial<Pick<TokenDTO, 'status' | 'quota'>>,
) {
  qc.setQueriesData<TokenListResponse | undefined>({ queryKey: TOKENS_KEY }, (prev) => {
    if (!prev) return prev;
    let changed = false;
    const next = prev.data.map((row) => {
      if (row.id !== id) return row;
      changed = true;
      return { ...row, ...patch };
    });
    return changed ? { ...prev, data: next } : prev;
  });
}

export function useDisableToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => postAction(id, 'disable'),
    onSuccess: (resp, id) => {
      const newStatus = resp.data.status;
      if (typeof newStatus === 'number') {
        patchListCaches(qc, id, { status: newStatus });
      }
    },
  });
}

export function useEnableToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => postAction(id, 'enable'),
    onSuccess: (resp, id) => {
      const newStatus = resp.data.status;
      if (typeof newStatus === 'number') {
        patchListCaches(qc, id, { status: newStatus });
      }
    },
  });
}

export function useUpdateQuota() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, quota }: { id: number; quota: number }): Promise<WriteResponse> => {
      const res = await fetch(`/api/v1/tokens/${id}/quota`, {
        method: 'PUT',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ quota }),
      });
      return parseWriteResponse(res, 'update quota');
    },
    onSuccess: (resp, vars) => {
      const newQuota = resp.data.quota;
      if (typeof newQuota === 'number') {
        patchListCaches(qc, vars.id, { quota: newQuota });
      }
    },
  });
}
