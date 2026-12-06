import { describe, expect, it } from 'vitest'
import { routesFromSettings, routesToSettings, validateRoutePattern } from './intent-routing'

describe('routesFromSettings', () => {
  it('lifts legacy single target into one default route', () => {
    const out = routesFromSettings({
      target_channel_id: 5,
      target_model: 'gpt-4o-mini',
      system_prompt: 'sp',
    })
    expect(out).toEqual([
      { is_default: true, target_channel_id: 5, target_model: 'gpt-4o-mini', system_prompt: 'sp' },
    ])
  })

  it('returns existing routes verbatim when present', () => {
    const r = [
      { match_type: 'exact' as const, pattern: 'gpt-4o', target_channel_id: 1, target_model: 'x' },
    ]
    expect(routesFromSettings({ routes: [...r] })).toEqual(r)
  })

  it('returns [] when nothing configured', () => {
    expect(routesFromSettings({})).toEqual([])
    expect(routesFromSettings(undefined)).toEqual([])
  })
})

describe('routesToSettings', () => {
  it('emits routes only and drops legacy fields', () => {
    const out = routesToSettings([
      { is_default: true, target_channel_id: 5, target_model: 'gpt-4o-mini' },
    ])
    expect(out).toEqual({
      routes: [{ is_default: true, target_channel_id: 5, target_model: 'gpt-4o-mini' }],
    })
    expect((out as any).target_channel_id).toBeUndefined()
  })

  it('clears match_type/pattern on default rows', () => {
    const out = routesToSettings([
      {
        is_default: true,
        match_type: 'exact',
        pattern: 'gpt-4o',
        target_channel_id: 5,
        target_model: 'x',
      },
    ])
    expect(out.routes?.[0].match_type).toBeUndefined()
    expect(out.routes?.[0].pattern).toBeUndefined()
  })
})

describe('validateRoutePattern', () => {
  it('rejects bad regex', () => {
    expect(validateRoutePattern('regex', '(')).not.toBeNull()
  })
  it('accepts good regex', () => {
    expect(validateRoutePattern('regex', '^claude-.*$')).toBeNull()
  })
  it('accepts good glob', () => {
    expect(validateRoutePattern('glob', 'claude-*')).toBeNull()
  })
  it('exact/prefix passes any non-empty pattern', () => {
    expect(validateRoutePattern('exact', 'gpt-4o')).toBeNull()
    expect(validateRoutePattern('prefix', 'gpt-')).toBeNull()
  })
  it('rejects empty pattern', () => {
    expect(validateRoutePattern('exact', '')).not.toBeNull()
  })
})
