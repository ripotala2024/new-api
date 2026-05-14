import type { IntentInterceptConfig, IntentMatchType, IntentRoute } from '../types'

export function routesFromSettings(ic?: IntentInterceptConfig): IntentRoute[] {
  if (!ic) return []
  if (ic.routes && ic.routes.length > 0) return [...ic.routes]
  if (ic.target_channel_id || ic.target_model) {
    return [
      {
        is_default: true,
        target_channel_id: ic.target_channel_id ?? null,
        target_model: ic.target_model ?? '',
        system_prompt: ic.system_prompt ?? '',
      },
    ]
  }
  return []
}

export function routesToSettings(
  routes: IntentRoute[],
): Pick<IntentInterceptConfig, 'routes'> {
  const cleaned = routes.map((r) => {
    if (r.is_default) {
      const { match_type: _mt, pattern: _p, ...rest } = r
      return { ...rest, is_default: true }
    }
    return r
  })
  return { routes: cleaned }
}

export function validateRoutePattern(
  matchType: IntentMatchType,
  pattern: string,
): string | null {
  if (!pattern) return 'pattern 必填'
  if (matchType === 'regex') {
    try {
      new RegExp(pattern)
    } catch (e) {
      return `regex: ${(e as Error).message}`
    }
  }
  // glob 极简：* / ? + 字面量，永远是合法 regex，无需校验
  return null
}
