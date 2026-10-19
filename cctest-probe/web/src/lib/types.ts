/**
 * 后端 RunView 的镜像。
 *
 * 敏感字段全部可选：后端对未登录用户**不下发这些键**（而非置空），
 * 所以前端必须按"键不存在就不渲染"处理，不要给默认值兜底——
 * 兜底会让脱敏后的页面显示出 0 分、空对象这类误导性内容。
 */
export interface RunView {
  id: number;
  tier_id: string;
  model: string;
  depth: 'shallow' | 'deep';
  mode: string;
  status: 'pending' | 'running' | 'done' | 'failed';
  started_at: number;
  finished_at?: number;

  verdict_key?: string;
  total_score?: number;
  latency_ms?: number;

  /** 归因结论对两种角色都开放，是"得分怎么来的"的核心证据 */
  swap_suspected?: boolean;
  attribution?: Attribution;

  /** 未登录时的归并失败分类 */
  failure_class?: 'no_data' | 'abnormal';

  /* 以下仅管理员可见 */
  failure_kind?: string;
  error_message?: string;
  response_model?: string;
  stream_channel?: string;
  non_stream_channel?: string;
  scores?: Record<string, number>;
  token_audit?: TokenAudit;
  provider?: string;
}

export interface Attribution {
  prediction: string;
  probability: number;
  family: string;
  familyProbability: number;
  claimedInBank: boolean;
  usedOutputs: number;
  swapSuspected: boolean;
  top: Array<{ model: string; probability: number }>;
  reason: string;
}

export interface TokenAudit {
  rows?: Array<Record<string, number | string>>;
  totalCost?: number;
  baselineTotalCost?: number;
  overallRatio?: number;
  cacheHitRate?: number;
  anomalies?: string[];
}

export interface ComboModel {
  model: string;
  latest: RunView | null;
}

export interface TierView {
  id: string;
  name: string;
  models: ComboModel[];
}

export interface OverviewResponse {
  tiers: TierView[];
}

export interface ConfigResponse {
  tiers: TierView[];
  target_url: string;
}

export interface DetailResponse {
  tier: string;
  model: string;
  /** 浅测与深测分开：两者 total 不可比，不能画在一条线上 */
  shallow_trend: RunView[];
  deep_trend: RunView[];
  recent: RunView[];
}

export interface RunsResponse {
  runs: RunView[];
}

export interface SessionResponse {
  is_admin: boolean;
}

export type Depth = 'shallow' | 'deep';
