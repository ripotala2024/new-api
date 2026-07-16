import { describe, it, expect } from 'bun:test'
import { resolvePlaceholders, validateSite, PLACEHOLDER_MAP } from '../sites/_schema'
import type { SiteConfig } from '../sites/_schema'
import { replaceAll, findResidual } from './replace'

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

describe('replace', () => {
  const map = { '__SITE_NAME__': 'DemoGW', '__API_BASE_URL__': 'https://api.demo.com' }

  it('替换全部出现', () => {
    const out = replaceAll('访问 __SITE_NAME__ 用 __API_BASE_URL__/v1 和 __API_BASE_URL__', map)
    expect(out).toBe('访问 DemoGW 用 https://api.demo.com/v1 和 https://api.demo.com')
  })
  const known = ['__SITE_NAME__', '__API_BASE_URL__']

  it('不误伤 snake_case 普通文本', () => {
    const src = 'const my_var = 1; a__b; _x_'
    expect(replaceAll(src, map)).toBe(src)
    expect(findResidual(src, known)).toEqual([])
  })
  it('不误伤框架内部占位符', () => {
    const src = '/* __PURE__ */ x = __VP_HASH_MAP__; __VUE__'
    expect(findResidual(src, known)).toEqual([])
  })
  it('findResidual 只检出已知占位符残留', () => {
    expect(findResidual('__SITE_NAME__ 与 __PURE__', known)).toEqual(['__SITE_NAME__'])
  })
  it('全部替换后无残留', () => {
    const out = replaceAll('__SITE_NAME__ __API_BASE_URL__', map)
    expect(findResidual(out, known)).toEqual([])
  })
})
