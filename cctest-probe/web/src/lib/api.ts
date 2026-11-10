import type {
  QualityBatch,
  QualityTrendResponse,
  AvailabilityResponse,
  ConfigResponse,
  DetailResponse,
  ManualTestRow,
  ModelCatalogResponse,
  OverviewResponse,
  ProbesResponse,
  RunsResponse,
  SessionResponse,
  SettingsOverride,
  SettingsResponse,
} from './types';

/** 后端错误响应统一是 {"error": "..."} */
interface ErrorPayload {
  error?: string;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  // FormData 必须让浏览器自己填 Content-Type：multipart 的 boundary 由它生成，
  // 手设 application/json 会把 boundary 冲掉，服务端随即解析失败。
  const isForm = init?.body instanceof FormData;
  const resp = await fetch(path, {
    ...init,
    headers: isForm
      ? { ...init?.headers }
      : { 'Content-Type': 'application/json', ...init?.headers },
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

export const fetchOverview = (signal?: AbortSignal) => request<OverviewResponse>('/api/overview', { signal });

export const fetchQualityTrend = (tier: string, model: string, signal: AbortSignal) =>
  request<QualityTrendResponse>(
    `/api/quality/trend?tier=${encodeURIComponent(tier)}&model=${encodeURIComponent(model)}`,
    { signal },
  );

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

/**
 * 单个组合触发深测。会真实消耗 credit 与目标站 token，调用方须提示成本。
 * 浅测已停用，故不再传 depth（后端默认深测）。
 */
export const triggerProbe = (tier: string, model: string) =>
  request<{ status: string }>('/api/probe', {
    method: 'POST',
    body: JSON.stringify({ tier, model }),
  });

/**
 * Accept a service-owned background batch; poll its status separately.
 *
 * scope 传检测范围 id（看板上的一个分组 Tab）时只测该范围，省略则测全部。
 * 按 Tab 测是常态：一轮全量是几十次付费检测，而运维通常只关心眼前这一组。
 */
export const triggerProbeAll = (scope?: string) =>
  request<QualityBatch>(`/api/probe-all${scope ? `?scope=${encodeURIComponent(scope)}` : ''}`, {
    method: 'POST',
  });
export const fetchBatchStatus = () => request<QualityBatch>('/api/probe-all');

export const fetchSettings = () => request<SettingsResponse>('/api/settings');

/**
 * 各档位可见的模型清单，仅用于模型输入框的候选提示。
 *
 * **不是白名单**：目标站的 /v1/models 与实际可调用集合不一致（实测 tier3
 * 的清单里没有它正在正常探通的 gpt-6.1-sol）。所以模型框必须保留手输，
 * 这个接口失败时静默降级即可，不要拦保存。
 */
export const fetchModelCatalog = () => request<ModelCatalogResponse>('/api/model-catalog');

/**
 * 可用性侧的候选清单：用**分组 sk** 打**可用性站**，键是分组 id。
 *
 * 与质量侧是两套数据：不同的站、不同的凭据、不同的键空间。实测该站的
 * /v1/models 与配置完全一致（9/9），比质量侧可信，但仍保留手输。
 */
export const fetchAvailModelCatalog = () =>
  request<ModelCatalogResponse>('/api/model-catalog?scope=availability');

/**
 * 保存配置覆盖。热生效，无需重启。
 *
 * 传入的 override 是一份全量覆盖意图而非增量补丁：省略的字段会回落到
 * probe.yaml 初值。故调用方必须提交完整的当前编辑状态，只传改动的那
 * 一个字段会把其他项一并重置。
 */
export const saveSettings = (override: SettingsOverride, note: string) =>
  request<{ status: string; revision: number }>('/api/settings', {
    method: 'POST',
    body: JSON.stringify({ note, override }),
  });

/** 原始 JSON 不走 request：它返回 cctest 原文而非我们的包装结构。 */
export async function fetchRunRaw(id: number): Promise<string> {
  const resp = await fetch(`/api/runs/${id}/raw`);
  if (!resp.ok) throw new ApiError(`获取原始响应失败（${resp.status}）`, resp.status);
  return JSON.stringify(await resp.json(), null, 2);
}

/* ===== 可用性检测 ===== */

export const fetchAvailability = () => request<AvailabilityResponse>('/api/availability');

export const fetchProbes = (tier: string, group: string, model: string) =>
  request<ProbesResponse>(
    `/api/availability/probes?tier=${encodeURIComponent(tier)}` +
      `&group=${encodeURIComponent(group)}&model=${encodeURIComponent(model)}`,
  );

/**
 * 手工探一个组合。探针免费（不花 cctest credit），但会真实打到目标站，
 * 故仍计入该档位令牌的额度与主站消费日志。
 */
export const triggerAvailProbe = (tier: string, group: string, model: string) =>
  request<{ status: string }>('/api/availability/probe', {
    method: 'POST',
    body: JSON.stringify({ tier, group, model }),
  });

/**
 * 手工探全部组合。走完整一轮（含"同轮全失败判为探针侧异常"的判定），
 * 故与逐个点一遍不等价——后者每次只有一个组合，判不出探针侧异常。
 */
export const triggerAvailProbeAll = () =>
  request<{ status: string }>('/api/availability/probe-all', { method: 'POST' });

/**
 * 清除一个分组的全部探针历史与状态。**不可逆**，调用方必须二次确认。
 *
 * 与停用是两个独立动作：停用随时能开回来，这个删掉就没了。返回删除的
 * 记录条数，供提示"已清除 N 条"——0 条也是正常结果（从未探测过）。
 */
export const purgeAvailGroup = (tier: string, group: string) =>
  request<{ status: string; deleted: number }>('/api/availability/group-purge', {
    method: 'POST',
    body: JSON.stringify({ tier, group }),
  });

/** 人工实测总览。仅管理员可取。 */
export const fetchManualTests = () =>
  request<{ items: ManualTestRow[] }>('/api/manual-tests');

/**
 * 保存一条人工实测结果。创建与更新共用这一个端点。
 *
 * form 不带 image 字段时只改结论、日期与开关（Settings 里拨开关走的就是
 * 这条路），库里没有该组合则服务端回 400。
 */
export const saveManualTest = (form: FormData) =>
  request<{ status: string }>('/api/manual-tests', { method: 'POST', body: form });

/** 删一条人工实测结果及其截图。幂等。 */
export const deleteManualTest = (tier: string, model: string) => {
  // 必经 URLSearchParams：模型名含 "/"，手拼 query 会在路由层就错开。
  const q = new URLSearchParams({ tier, model });
  return request<{ status: string }>(`/api/manual-tests?${q}`, { method: 'DELETE' });
};
