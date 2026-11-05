/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { describe, expect, test } from 'vitest'

import {
  getCompletionRatioInfo,
  parseCompletionRatioMeta,
} from '../completion-ratio-meta'

describe('parsing the backend payload', () => {
  test('a locked entry keeps both the flag and the pinned ratio', () => {
    const meta = parseCompletionRatioMeta(
      '{"gpt-4o-2024-05-13":{"ratio":3,"locked":true}}'
    )
    expect(meta['gpt-4o-2024-05-13']).toEqual({ ratio: '3', locked: true })
  })

  test('an unlocked entry is parsed but not marked locked', () => {
    const meta = parseCompletionRatioMeta(
      '{"custom":{"ratio":2,"locked":false}}'
    )
    expect(meta.custom).toEqual({ ratio: '2', locked: false })
  })

  test('a fractional ratio survives the number to string conversion', () => {
    const meta = parseCompletionRatioMeta('{"m":{"ratio":1.5,"locked":true}}')
    expect(meta.m.ratio).toBe('1.5')
  })

  test('a zero ratio is preserved rather than treated as missing', () => {
    // 0 is a legitimate pinned ratio (free completions); dropping it would
    // render the banner with a "-" and hide the real value.
    const meta = parseCompletionRatioMeta('{"m":{"ratio":0,"locked":true}}')
    expect(meta.m).toEqual({ ratio: '0', locked: true })
  })
})

describe('tolerating unexpected shapes', () => {
  test('malformed JSON yields an empty map instead of throwing', () => {
    // A throw here would break the entire pricing editor, which is far worse
    // than losing the lock indicators.
    expect(parseCompletionRatioMeta('{broken')).toEqual({})
  })

  test('empty, null and undefined input yield an empty map', () => {
    expect(parseCompletionRatioMeta('')).toEqual({})
    expect(parseCompletionRatioMeta(null)).toEqual({})
    expect(parseCompletionRatioMeta(undefined)).toEqual({})
  })

  test('a non-object payload yields an empty map', () => {
    expect(parseCompletionRatioMeta('[1,2]')).toEqual({})
    expect(parseCompletionRatioMeta('"text"')).toEqual({})
  })

  test('a string ratio is accepted, as a hand-edited option row may carry one', () => {
    const meta = parseCompletionRatioMeta('{"m":{"ratio":"2.5","locked":true}}')
    expect(meta.m).toEqual({ ratio: '2.5', locked: true })
  })

  test('an unparseable ratio still preserves the locked flag', () => {
    // `locked` is what gates the UI. Discarding the entry because its ratio is
    // unreadable would re-enable a field the backend ignores.
    const meta = parseCompletionRatioMeta('{"m":{"ratio":null,"locked":true}}')
    expect(meta.m).toEqual({ ratio: '', locked: true })
  })

  test('a non-boolean locked value is not treated as locked', () => {
    // Only an explicit `true` locks the field, so a truthy-but-wrong type
    // cannot disable pricing input by accident.
    const meta = parseCompletionRatioMeta('{"m":{"ratio":2,"locked":"yes"}}')
    expect(meta.m.locked).toBe(false)
  })

  test('a malformed entry does not discard its siblings', () => {
    const meta = parseCompletionRatioMeta(
      '{"good":{"ratio":3,"locked":true},"bad":null}'
    )
    expect(meta.good).toEqual({ ratio: '3', locked: true })
    expect(meta.bad).toEqual({ ratio: '', locked: false })
  })
})

describe('looking up a single model', () => {
  const meta = parseCompletionRatioMeta(
    '{"locked-model":{"ratio":3,"locked":true}}'
  )

  test('a known model returns its info', () => {
    expect(getCompletionRatioInfo(meta, 'locked-model')).toEqual({
      ratio: '3',
      locked: true,
    })
  })

  test('an unknown model is reported as unlocked', () => {
    // The backend only emits entries for models present in the ratio maps, so
    // a freshly added model is absent. Defaulting to locked would disable its
    // completion price for no reason.
    expect(getCompletionRatioInfo(meta, 'brand-new')).toEqual({
      ratio: '',
      locked: false,
    })
  })
})
