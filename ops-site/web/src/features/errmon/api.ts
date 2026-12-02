// 报错监控页面的接口地址与口径常量。接口、参数名（分页用 p）、默认值与旧页一致，
// 见 docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/errmon.md。

export const API = '/f/errmon/api'
export const NAV_ID = 'errmon'
export const LIST_PATH = '/f/errmon/'
export const DETAIL_PATH = '/f/errmon/detail'
export const PAGE_SIZE = 20
export const READONLY_TITLE = '只读权限，无法操作'

// 外壳内的详情路由，与钉钉告警链接 /f/errmon/detail?event=<id> 同格式。
export function detailRoute(eventId: number | string) {
  return `${DETAIL_PATH}?event=${encodeURIComponent(String(eventId))}`
}

// 事件级接口：事件 ID 作为路径段经 encodeURIComponent（旧页 detail.js 的 api()）。
export function eventURL(eventId: number | string, suffix = '') {
  return `${API}/events/${encodeURIComponent(String(eventId))}${suffix}`
}

// 日志归集的跨站链路接口。参数按给定顺序拼接且保留空值：两处调用方的取参规则不同
// （Tab① 四个键始终带上，抽屉只带非空的请求 ID），由调用方决定传哪些键。
export function traceURL(params: Array<[string, string]>) {
  return `/f/logaggr/api/trace?${new URLSearchParams(params).toString()}`
}
