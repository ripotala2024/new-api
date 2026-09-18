import type { BrandInfo } from './brand';
import type {
  LoginResult,
  LogPage,
  Overview,
  ServiceItem,
  Session,
  TokenDetail,
} from './types';

/** 会话 key 从 tv 迁到 tp：旧 sessionStorage 会失效，需重新粘贴令牌 */
const SESSION_KEY = 'tp';

/** 服务端返回的业务错误。status 用于区分「令牌失效需重新登录」与「上游故障」。 */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = 'ApiError';
  }

  /**
   * 是否为限流。限流是可重试的瞬时状态，不该按普通错误处理 ——
   * 已加载的数据仍然有效，只需提示用户稍后再试。
   */
  get isRateLimited(): boolean {
    return this.status === 429;
  }
}

/**
 * 需要令牌的接口统一走 POST + JSON body。
 * 不用 URL query 传令牌：那会被反代访问日志和浏览器历史记录下来。
 */
async function post<T>(path: string, body: Record<string, unknown>): Promise<T> {
  const resp = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });

  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    const msg = typeof data?.error === 'string' ? data.error : '请求失败';
    throw new ApiError(msg, resp.status);
  }
  return data as T;
}

export function login(token: string): Promise<LoginResult> {
  return post<LoginResult>('/api/login', { token });
}

/** 统计与日志共用的筛选条件。startSec 为 0 表示不限时间。 */
export interface QueryFilter {
  modelName: string;
  startSec: number;
  endSec: number;
}

export function fetchOverview(s: Session, f: QueryFilter): Promise<Overview> {
  return post<Overview>('/api/overview', {
    token: s.token,
    station: s.station,
    model_name: f.modelName,
    start_timestamp: f.startSec,
    end_timestamp: f.endSec,
  });
}

export function fetchLogs(
  s: Session,
  params: QueryFilter & { page: number; pageSize: number; type: number },
): Promise<LogPage> {
  return post<LogPage>('/api/logs', {
    token: s.token,
    station: s.station,
    page: params.page,
    page_size: params.pageSize,
    type: params.type,
    model_name: params.modelName,
    start_timestamp: params.startSec,
    end_timestamp: params.endSec,
  });
}

/**
 * 令牌档案与绑定分组。不接受时间筛选：分组绑定、倍率、模型清单都与区间无关，
 * 服务端按令牌+站点缓存。
 */
export function fetchTokenDetail(s: Session): Promise<TokenDetail> {
  return post<TokenDetail>('/api/token-detail', {
    token: s.token,
    station: s.station,
  });
}

/**
 * 门户扩展服务菜单。原始 body：`{ items: ServiceItem[] }`，无 success 信封。
 * 不携带用户令牌。
 */
export async function fetchServices(): Promise<ServiceItem[]> {
  const resp = await fetch('/api/services');
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    const msg = typeof data?.error === 'string' ? data.error : '加载服务菜单失败';
    throw new ApiError(msg, resp.status);
  }
  const items = (data as { items?: ServiceItem[] })?.items;
  return Array.isArray(items) ? items : [];
}

/**
 * 门户品牌文案。原始 body 为 snake_case 字段，映射为 BrandInfo。
 * 失败时抛 ApiError，调用方应保留默认品牌。
 */
export async function fetchBrand(): Promise<BrandInfo> {
  const resp = await fetch('/api/brand');
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    const msg = typeof data?.error === 'string' ? data.error : '加载品牌配置失败';
    throw new ApiError(msg, resp.status);
  }
  const d = data as Record<string, unknown>;
  const str = (k: string) => (typeof d[k] === 'string' ? (d[k] as string) : '');
  return {
    company: str('company'),
    short: str('short'),
    product: str('product'),
    tagline: str('tagline'),
    heroTitle: str('hero_title'),
    heroSubtitle: str('hero_subtitle'),
    copyright: str('copyright'),
    faqUrl: str('faq_url'),
  };
}

/** 会话存 sessionStorage：关闭标签即清空，令牌不长期驻留。 */
export function saveSession(s: Session): void {
  sessionStorage.setItem(SESSION_KEY, JSON.stringify(s));
}

export function loadSession(): Session | null {
  const raw = sessionStorage.getItem(SESSION_KEY);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Session;
    return parsed?.token ? parsed : null;
  } catch {
    return null;
  }
}

export function clearSession(): void {
  sessionStorage.removeItem(SESSION_KEY);
}
