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

/**
 * 配置页视图。每个可改项都配一个 *_yaml 兄弟字段，存的是 probe.yaml 里的初值。
 *
 * 并排显示两者是刻意的：这类"文件给初值、库为准"的设计最容易踩的坑是运维
 * 改了 yaml、重启、没反应、查不出原因。把覆盖关系摆在界面上，这件事就不会发生。
 */
export interface SettingsResponse {
  /** 0 表示全部用 probe.yaml 初值，没有任何页面改动 */
  revision: number;
  note: string;
  updated_at: number;
  /** 非空表示库里的覆盖没生效，当前跑的是 yaml 初值，页面必须显眼提示 */
  override_error?: string;
  schedule: ScheduleSettings;
  tiers: TierSettings[];
  history: SettingsRevision[];
}

export interface ScheduleSettings {
  deep_cron: string;
  deep_cron_yaml: string;
  deep_enabled: boolean;
  deep_enabled_yaml: boolean;
  check_token_usage: boolean;
  check_token_usage_yaml: boolean;
  retention_days: number;
  retention_days_yaml: number;
  public_enabled: boolean;
  public_enabled_yaml: boolean;
  /** 只读：并发闸门是固定容量的 channel，热改要换实现 */
  concurrency: number;
}

export interface TierSettings {
  id: string;
  name: string;
  name_yaml: string;
  /** 空串表示回落到 schedule.deep_cron 兜底节奏 */
  cron: string;
  cron_yaml: string;
  effective_cron: string;
  models: string[];
  models_yaml: string[];
  /** 0 表示该档当前永不触发（定时停用），页面须明示 */
  next_run: number;
}

export interface SettingsRevision {
  id: number;
  note: string;
  created_at: number;
}

/**
 * 配置覆盖请求体。省略的字段表示"不覆盖，用 yaml 初值"。
 *
 * 全部可选是这个结构的关键：传 `{}` 就是把所有项恢复成 yaml 初值，
 * 而传 `{deep_cron: "..."}` 只动那一项。
 */
export interface SettingsOverride {
  deep_cron?: string;
  deep_enabled?: boolean;
  check_token_usage?: boolean;
  retention_days?: number;
  public_enabled?: boolean;
  tiers?: Record<string, TierOverride>;
}

export interface TierOverride {
  name?: string;
  cron?: string;
  models?: string[];
}
