/**
 * 后端 RunView 的镜像。
 *
 * 敏感字段全部可选：后端对未登录用户**不下发这些键**（而非置空），
 * 所以前端必须按"键不存在就不渲染"处理，不要给默认值兜底——
 * 兜底会让脱敏后的页面显示出 0 分、空对象这类误导性内容。
 */
export interface QualityBatch {
  recovering: boolean;
  id: number;
  running: boolean;
  total: number;
  queued: number;
  active: number;
  completed: number;
  failed: number;
  cancelled: number;
  started_at: number;
  finished_at: number;
  jobs: Array<{
    tier_id: string;
    model: string;
    state: 'queued' | 'running' | 'done' | 'failed' | 'cancelled';
  }> | null;
}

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

/**
 * 人工智力测试结果。只在该组合配过截图、且（对访客）开关打开时存在。
 *
 * public_visible 只对管理员下发：访客拿不到不可见的条目，这个字段对他们
 * 恒为 true，给出来只会让人以为还有别的状态。
 */
export interface ManualTestView {
  image_url: string;
  /** 卡面缩略图。缩略图文件缺失时字段消失（旧记录补生成之前就是这样）。 */
  thumb_url?: string;
  conclusion: string;
  tested_on: string;
  /**
   * 人工给的 0-100 分。没填时字段消失。
   *
   * 判「有没有填」必须用 `score !== undefined` 而不是真值判断：
   * 0 分是合法取值，`if (score)` 会把它当成没填。
   */
  score?: number;
  public_visible?: boolean;
}

export interface ComboModel {
  skip_reason?: string;
  model: string;
  latest: RunView | null;
  manual_test?: ManualTestView;
}

/** Settings 人工实测总览的一行。仅管理员可取。 */
export interface ManualTestRow {
  tier_id: string;
  tier_name: string;
  parent_tier_name?: string;
  model: string;
  image_url: string;
  conclusion: string;
  tested_on: string;
  public_visible: boolean;
  /** 0-100，或 -1 表示未填（这张表只给管理员，故原样下发哨兵值）。 */
  score: number;
  /** 库里有记录但图片文件不在。页面要标出来并给删除入口，不能显示破图。 */
  image_missing: boolean;
  /** 该组合已不在当前配置里（yaml 删了档位或移出了模型）。 */
  orphan: boolean;
  updated_at: number;
}

export interface TierView {
  parent_tier_id?: string;
  parent_tier_name?: string;
  id: string;
  name: string;
  models: ComboModel[];
}

export interface OverviewResponse {
  tiers: TierView[];
}

export interface QualityTrendResponse {
  from: number;
  to: number;
  runs: RunView[];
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
  quality_by_group: boolean;
  /** 0 表示全部用 probe.yaml 初值，没有任何页面改动 */
  revision: number;
  note: string;
  updated_at: number;
  /** 非空表示库里的覆盖没生效，当前跑的是 yaml 初值，页面必须显眼提示 */
  override_error?: string;
  /** 质量检测的目标站，只读。与 availability.base_url 是两个不同的站 */
  target_url: string;
  schedule: ScheduleSettings;
  availability: AvailabilitySettings;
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

  /** 空串表示回落到 availability.cron 兜底节奏 */
  availability_cron: string;
  availability_cron_yaml: string;
  effective_availability_cron: string;
  /** 0 表示该档可用性探测永不触发 */
  avail_next_run: number;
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

  avail_enabled?: boolean;
  avail_cron?: string;
  avail_fail_threshold?: number;
  avail_recover_threshold?: number;
  /** 0 表示不清理，是合法意图而非"未设置" */
  avail_retention_days?: number;
  avail_probe_timeout_sec?: number;
  /** 按档位覆盖可用性节奏。缺键即回落 avail_cron */
  avail_tier_cron?: Record<string, string>;
  /** 按分组 id 覆盖模型清单 */
  avail_groups?: Record<string, GroupOverride>;

  tiers?: Record<string, TierOverride>;
}

export interface TierOverride {
  name?: string;
  cron?: string;
  models?: string[];
}

export interface GroupOverride {
	public_hidden?: boolean;
	hidden_models?: string[];
  testing_disabled?: boolean;
  excluded_models?: string[];
  /**
   * 空数组表示"清空"（该分组不做可用性检测），是允许的。
   * 这与质量侧 TierOverride.models 清空被后端拒绝相反，不要对齐两者。
   */
  models?: string[];
  /**
   * 停用这条线路：不派发探针，客户侧看板不显示它。
   *
   * 与 models 清空是两件事：清空会丢掉清单，恢复要重配；停用是可逆开关，
   * 清单原样留着。
   */
  disabled?: boolean;
}

/* ===== 可用性检测 ===== */

/**
 * 可用性状态三态。
 *
 * unknown 与 down 必须在页面上区分开：前者是"还没攒够样本"（新加的模型、
 * 刚重启的服务、刚清理完的库），后者是"确实挂了"。把 unknown 画成红色
 * 等于凭空抹黑自己的服务。
 */
export type AvailStatus = 'up' | 'down' | 'unknown';

/**
 * 后端 ProbeView 的镜像。
 *
 * outcome 对两种角色取值域不同：未登录拿到归并后的三类
 * （ok / failed / no_data），管理员拿到四态原值。前端按字符串处理，
 * 不要穷举——新增一种判定时不该让页面崩。
 *
 * 管理员专属字段全部可选，理由同 RunView：后端不下发而非置空。
 */
export interface ProbeView {
  tier_id: string;
  /** 分组 id。两种角色都下发——公开页靠它分区 */
  group_id: string;
  model: string;
  outcome: string;
  latency_ms: number;
  probed_at: number;

  /* 以下仅管理员可见 */
  http_status?: number;
  error_message?: string;
  provider?: string;
  source?: 'scheduled' | 'manual';
  /**
   * 空串/缺失 = 正常轮，'probe_side' = 探针侧异常轮。
   * 仅管理员可见；未登录靠归并后的 outcome='no_data' 得到同一结论。
   */
  round_verdict?: string;
}

export interface AvailModel {
  skip_reason?: string;
  model: string;
  status: AvailStatus;
  latest: ProbeView | null;
  /** null 表示窗口内没有有效样本——页面要显示"—"而不是 0% */
  uptime_percent: number | null;
  sample_count: number;
  /** 被排除出可用率的探针侧失败数。偏高说明我们自己的监控有问题 */
  probe_side_count: number;
  consecutive_fails: number;
  consecutive_oks: number;
  /** 状态翻转时刻，供显示"已故障多久" */
  changed_at: number;
  /** 0 表示永不触发（停用或节奏被改坏），页面须明示 */
  next_probe: number;
}

/**
 * 一个分组：一条上游线路。
 *
 * group_name 是中文名（如「1-Claude专属1-AWS直连」），对两种角色都下发——
 * 客户需要看懂自己用的是哪条线路。
 */
export interface AvailGroup {
  group_id: string;
  group_name: string;
  /** 仅管理员可见。非空表示该分组需要特殊客户端特征才能探通 */
  client_profile?: string;
  /**
   * 这条线路已停用。**只会出现在管理员的响应里**——客户侧的停用分组
   * 整个不下发，所以前端不必为客户角色处理这个状态。
   */
  disabled?: boolean;
  /** 空数组表示该分组未配置模型，页面要显示空态而非隐藏分组 */
  models: AvailModel[];
  /** 折叠头用的聚合，服务端算好 */
  up_count: number;
  down_count: number;
  unknown_count: number;
  /** null 表示该分组窗口内没有有效样本 */
  uptime_percent: number | null;
}

export interface AvailTier {
  id: string;
  name: string;
  /** 空数组表示该档未配置任何分组，页面要显示空态而非隐藏档位 */
  groups: AvailGroup[];
}

export interface AvailabilityResponse {
  enabled: boolean;
  uptime_window_h: number;
  fail_threshold: number;
  recover_threshold: number;
  tiers: AvailTier[];
}

export interface ProbesResponse {
  tier: string;
  group: string;
  model: string;
  probes: ProbeView[];
}

export interface AvailabilitySettings {
  enabled: boolean;
  enabled_yaml: boolean;
  cron: string;
  cron_yaml: string;
  probe_timeout_sec: number;
  probe_timeout_sec_yaml: number;
  fail_threshold: number;
  fail_threshold_yaml: number;
  recover_threshold: number;
  recover_threshold_yaml: number;
  /** 0 表示不清理 */
  retention_days: number;
  retention_days_yaml: number;
  /** 只读，理由同 ScheduleSettings.concurrency */
  concurrency: number;
  /** 只读：换目标站要重新装配探针。展示它让人一眼看到在探哪个站 */
  base_url: string;
  /** 23 条线路 */
  groups: AvailGroupSettings[];
}

/**
 * 配置页上的一个分组。
 *
 * 只有 models 与 disabled 可编辑：id/tier/sk/client_profile 都只能改
 * probe.yaml，前三者是结构与凭据，后者是目标站策略。sk 不在这个结构里。
 */
export interface AvailGroupSettings {
	public_hidden: boolean;
	public_hidden_yaml: boolean;
	hidden_models: string[];
	hidden_models_yaml: string[];
  testing_disabled: boolean;
  testing_disabled_yaml: boolean;
  excluded_models: string[];
  excluded_models_yaml: string[];
  id: string;
  tier: string;
  name: string;
  /** 空串表示不需要特殊客户端特征 */
  client_profile: string;
  models: string[];
  models_yaml: string[];
  /** 已停用：不派发探针，客户侧看板不显示它 */
  disabled: boolean;
  disabled_yaml: boolean;
  /**
   * 该分组当前没有可用的 sk（env 变量已回收）。只有停用中的分组才可能
   * 为 true——启用中缺 sk 配置根本加载不出来。
   *
   * 页面据此在「启用」开关上提前警示：否则打开开关、点保存，才被一句
   * 校验错误挡回来，而原因在 env 里。
   */
  sk_missing: boolean;
}

/* ===== 模型候选清单 ===== */

/**
 * 一个候选模型。两个归类字段分属两套检测，各自只在对应的配置段里用。
 */
export interface CatalogModel {
  id: string;
  /**
   * 质量检测的 cctest provider。为空表示归类不出（如 text-embedding-3-small、
   * mog-1）：cctest 只支持 claude / codex 两类，这类模型配进质量档位保存会被
   * 后端拒掉，故质量段要标灰区分。
   *
   * **可用性段不要用它** —— 那边归类不出照样探得通，看 proto。
   */
  provider?: string;
  /**
   * 可用性探针实际走的协议：anthropic / responses / chat_completions。
   * 恒非空，兼容端点是兜底。
   */
  proto: ProbeProto;
}

/** 可用性探针的三路协议，与后端 availability.ProtoKind.String() 对应。 */
export type ProbeProto = 'anthropic' | 'responses' | 'chat_completions';

/** 单档拉取结果。error 非空时 models 为空，但其他档位可能正常。 */
export interface CatalogTier {
  tier_id: string;
  models: CatalogModel[];
  error?: string;
}

export interface ModelCatalogResponse {
  tiers: CatalogTier[];
}
