/** 登录后保存在 sessionStorage 的会话信息。令牌是唯一凭据，服务端不存。 */
export interface Session {
  token: string;
  /** 上次命中的站点 id，后续请求带上以省去多站遍历 */
  station: string;
  stationName: string;
  tokenName: string;
}

export interface LoginResult {
  token_name: string;
  station: string;
  station_name: string;
}

/** GET /api/services 返回的扩展服务菜单项（不含令牌） */
export interface ServiceItem {
  id: string;
  title: string;
  url: string;
  /** 空串表示无图标；Task 5 再映射为 antd 图标 */
  icon: string;
}

/** 令牌状态，与主站 Token.Status 对齐 */
export const TokenStatus = {
  Enabled: 1,
  Disabled: 2,
  Expired: 3,
  Exhausted: 4,
} as const;

export interface Overview {
  station: string;
  station_name: string;
  token_name: string;
  status: number;
  status_text: string;
  /** 令牌所有者（主站 username） */
  owner: string;
  /** 所属部门名，未挂部门时为空串 */
  dept: string;
  group: string;
  remark: string;
  /** 货币符号，TOKENS 模式为空串 */
  symbol: string;
  /** true 时额度是 token 数量而非金额，不做小数展示 */
  is_tokens: boolean;
  /** quota 换算成金额的除数（金额 = quota / quota_scale）。TOKENS 模式为 1 */
  quota_scale: number;
  unlimited: boolean;
  remain: number;
  used: number;
  rpm_limit: number;
  /** -1 表示永不过期 */
  expired_time: number;
  created_time: number;
  /** 0 表示从未使用 */
  accessed_time: number;

  // 以下来自 /api/log/stat，上游失败时整组缺失
  request_count?: number;
  success_count?: number;
  failed_count?: number;
  consumed?: number;
  rpm?: number;
  tpm?: number;
  use_time_avg?: number;
  use_time_p95?: number;
  frt_avg?: number;
}

/** 日志类型，与主站 log type 对齐 */
export const LogType = {
  TopUp: 1,
  Consume: 2,
  Manage: 3,
  System: 4,
  Error: 5,
} as const;

export interface LogRow {
  id: number;
  type: number;
  created_at: number;
  model_name: string;
  quota: number;
  prompt_tokens: number;
  completion_tokens: number;
  /** 缓存读：输入中命中缓存的 token 数，是 prompt_tokens 的一部分而非额外增量 */
  cache_tokens: number;
  /** 缓存写入：首次建立缓存的 token 数，与缓存读是两笔独立用量 */
  cache_creation_tokens: number;
  use_time: number;
  /**
   * 首字延迟毫秒。仅流式且主站写入 other.frt 时 >0；
   * 非流或缺失为 0，前端显示 —。
   */
  frt: number;
  is_stream: boolean;
  content: string;
}

/** 模型类型，与后端 upstream.ModelType* 对齐 */
export const ModelType = {
  Chat: 'chat',
  Embedding: 'embedding',
  Image: 'image',
} as const;

/** 分组下的一个可用模型 */
export interface GroupModel {
  name: string;
  /** chat / embedding / image，后端按端点配置推断 */
  type: string;
}

/** 令牌绑定的一个分组。rank 由 groups 数组下标推出，1 即首选。 */
export interface TokenGroup {
  name: string;
  rank: number;
  /** 计费倍率。上游分组元信息取不到时为 null */
  ratio: number | null;
  description: string;
  /** 同 model_limits：Go 侧 nil 切片会成 null，读 .length 前必须判空 */
  models: GroupModel[] | null;
}

/** POST /api/token-detail 返回体 */
export interface TokenDetail {
  station: string;
  station_name: string;
  token_name: string;
  status: number;
  status_text: string;
  owner: string;
  dept: string;
  remark: string;
  rpm_limit: number;
  /** -1 表示永不过期 */
  expired_time: number;
  created_time: number;
  /** 0 表示从未使用 */
  accessed_time: number;
  /**
   * true 表示令牌走主站自动路由（group == "auto"），此时 groups 为空 ——
   * 由主站按用户可用分组自动择优，没有固定的优先级列表。
   */
  auto_route: boolean;
  /** 智能路由：组内渠道耗尽后是否可跨到下一分组降级重试 */
  smart_route_enabled: boolean;
  /** 跨分组重试，仅 auto_route 时有效 */
  cross_group_retry: boolean;
  /**
   * 令牌级模型白名单。为空表示不限，非空时与分组可用模型取交集。
   *
   * 标 null 是如实描述而非防御性宽松：Go 侧 nil 切片会序列化成 null，
   * 曾因此让详情页整页白屏。标出来后 TS 会强制调用方判空。
   */
  model_limits: string[] | null;
  groups: TokenGroup[] | null;
}

export interface LogPage {
  logs: LogRow[];
  total: number;
  page: number;
  page_size: number;
  station: string;
}
