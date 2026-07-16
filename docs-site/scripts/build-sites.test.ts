import { describe, it, expect } from 'bun:test'
import { resolvePlaceholders, validateSite, PLACEHOLDER_MAP } from '../sites/_schema'
import type { SiteConfig } from '../sites/_schema'

const base: SiteConfig = {
  id: 'demo', siteName: 'DemoGW', description: 'desc', tagline: 'tag',
  apiBaseUrl: 'https://api.demo.com', consoleUrl: '',
  logo: 'demo/logo.png', favicon: 'demo/favicon.ico',
  footerMessage: 'fm', copyright: 'cp',
}

describe('_schema', () => {
  it('resolvePlaceholders 回退 consoleUrl 到 apiBaseUrl', () => {
    const m = resolvePlaceholders(base)
    expect(m['__CONSOLE_URL__']).toBe('https://api.demo.com')
    expect(m['__SITE_NAME__']).toBe('DemoGW')
  })
  it('可选备案字段缺省为空串', () => {
    const m = resolvePlaceholders(base)
    expect(m['__ICP__']).toBe('')
    expect(m['__GONGAN__']).toBe('')
  })
  it('每个占位符都有解析值', () => {
    const m = resolvePlaceholders(base)
    for (const ph of Object.keys(PLACEHOLDER_MAP)) {
      expect(typeof m[ph]).toBe('string')
    }
  })
  it('validateSite 缺必填字段抛错含字段名', () => {
    expect(() => validateSite({ id: 'x', siteName: 'S' } as any))
      .toThrow(/apiBaseUrl/)
  })
})
