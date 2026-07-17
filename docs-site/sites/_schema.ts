export interface SiteConfig {
  id: string
  siteName: string
  description: string
  tagline: string
  apiBaseUrl: string
  consoleUrl: string
  logo: string
  favicon: string
  themeColor?: string
  footerMessage: string
  copyright: string
  icpBeian?: string
  gonganBeian?: string
}

// 占位符 → SiteConfig 字段名。单一事实源：正文/config/脚本共用。
export const PLACEHOLDER_MAP: Record<string, keyof SiteConfig> = {
  '__SITE_NAME__': 'siteName',
  '__SITE_DESC__': 'description',
  '__SITE_TAGLINE__': 'tagline',
  '__API_BASE_URL__': 'apiBaseUrl',
  '__CONSOLE_URL__': 'consoleUrl',
  '__FOOTER_MSG__': 'footerMessage',
  '__COPYRIGHT__': 'copyright',
  '__ICP__': 'icpBeian',
  '__GONGAN__': 'gonganBeian',
}

const REQUIRED: (keyof SiteConfig)[] = [
  'id', 'siteName', 'description', 'tagline',
  'apiBaseUrl', 'logo', 'favicon', 'footerMessage', 'copyright',
]

export function validateSite(cfg: Partial<SiteConfig>): asserts cfg is SiteConfig {
  const missing = REQUIRED.filter((k) => !cfg[k])
  if (missing.length > 0) {
    throw new Error(`站点配置 [${cfg.id ?? '?'}] 缺少必填字段: ${missing.join(', ')}`)
  }
}

// 备案号 → 前置分隔符 + 指向工信部的可点击链接；无备案号则为空串（页脚不显示）
// 注意：该值会被 build-sites 替换进 VitePress 内联的 window.__VP_SITE_DATA__=JSON.parse("...")
// 字符串之内（copyright 字段）。HTML 属性必须用单引号，双引号会提前闭合 JSON 字符串，
// 导致 JSON.parse 报错、site data 为 undefined、整站 SPA 路由失效（链接点击不跳转）。
function beianLink(icp?: string): string {
  if (!icp) return ''
  return ` · <a href='https://beian.miit.gov.cn/' target='_blank' rel='noopener'>${icp}</a>`
}

export function resolvePlaceholders(cfg: SiteConfig): Record<string, string> {
  const consoleUrl = cfg.consoleUrl || cfg.apiBaseUrl
  const full = { ...cfg, consoleUrl }
  const out: Record<string, string> = {}
  for (const [ph, field] of Object.entries(PLACEHOLDER_MAP)) {
    out[ph] = (full[field] as string | undefined) ?? ''
  }
  // 备案号特殊处理为链接（__GONGAN__ 暂无值时保持空）
  out['__ICP__'] = beianLink(cfg.icpBeian)
  return out
}
