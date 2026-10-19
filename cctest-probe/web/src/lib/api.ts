import type {
  ConfigResponse,
  DetailResponse,
  Depth,
  OverviewResponse,
  RunsResponse,
  SessionResponse,
} from './types';

/** 后端错误响应统一是 {"error": "..."} */
interface ErrorPayload {
  error?: string;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const resp = await fetch(path, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  });

  if (!resp.ok) {
    let msg = `请求失败（${resp.status}）`;
    try {
      const payload = (await resp.json()) as ErrorPayload;
      if (payload.error) msg = payload.error;
    } catch {
      // 响应体不是 JSON 时保留默认消息
    }
    throw new ApiError(msg, resp.status);
  }
  return (await resp.json()) as T;
}

export class ApiError extends Error {
  readonly status: number;

  constructor(message: string, status: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

export const fetchSession = () => request<SessionResponse>('/api/session');

export const fetchConfig = () => request<ConfigResponse>('/api/config');

export const fetchOverview = () => request<OverviewResponse>('/api/overview');

export const fetchDetail = (tier: string, model: string) =>
  request<DetailResponse>(
    `/api/detail?tier=${encodeURIComponent(tier)}&model=${encodeURIComponent(model)}`,
  );

export const fetchHistory = (before?: number) =>
  request<RunsResponse>(`/api/history${before ? `?before=${before}` : ''}`);

export const login = (password: string) =>
  request<SessionResponse>('/api/login', {
    method: 'POST',
    body: JSON.stringify({ password }),
  });

export const logout = () => request<SessionResponse>('/api/logout', { method: 'POST' });

/** 手工触发检测。会真实消耗 credit 与目标站 token，调用方须提示成本。 */
export const triggerProbe = (tier: string, model: string, depth: Depth) =>
  request<{ status: string }>('/api/probe', {
    method: 'POST',
    body: JSON.stringify({ tier, model, depth }),
  });

/** 原始 JSON 不走 request：它返回 cctest 原文而非我们的包装结构。 */
export async function fetchRunRaw(id: number): Promise<string> {
  const resp = await fetch(`/api/runs/${id}/raw`);
  if (!resp.ok) throw new ApiError(`获取原始响应失败（${resp.status}）`, resp.status);
  return JSON.stringify(await resp.json(), null, 2);
}
