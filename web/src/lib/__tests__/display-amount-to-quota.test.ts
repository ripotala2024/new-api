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
import { beforeEach, describe, expect, test } from 'vitest'

import { displayAmountToQuota, formatQuotaWithCurrency } from '@/lib/currency'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyConfig,
} from '@/stores/system-config-store'

const QUOTA_PER_UNIT = 500_000

function setCurrency(overrides: Partial<CurrencyConfig>) {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaPerUnit: QUOTA_PER_UNIT,
        ...overrides,
      },
    },
  }))
}

beforeEach(() => {
  setCurrency({ quotaDisplayType: 'USD' })
})

describe('conversion per display type', () => {
  test('USD multiplies by quotaPerUnit', () => {
    expect(displayAmountToQuota(2)).toBe(2 * QUOTA_PER_UNIT)
  })

  test('CNY divides out the USD exchange rate first', () => {
    setCurrency({ quotaDisplayType: 'CNY', usdExchangeRate: 7 })
    expect(displayAmountToQuota(7)).toBe(QUOTA_PER_UNIT)
  })

  test('CUSTOM uses its own exchange rate, not the USD one', () => {
    setCurrency({
      quotaDisplayType: 'CUSTOM',
      usdExchangeRate: 7,
      customCurrencyExchangeRate: 0.5,
    })
    // 0.5 custom units = $1 = 500_000 quota. Falling back to usdExchangeRate
    // here would produce a 14x error.
    expect(displayAmountToQuota(0.5)).toBe(QUOTA_PER_UNIT)
  })

  test('TOKENS is already raw quota and is only rounded', () => {
    setCurrency({ quotaDisplayType: 'TOKENS' })
    expect(displayAmountToQuota(2500)).toBe(2500)
    expect(displayAmountToQuota(1234.6)).toBe(1235)
  })
})

describe('non-numeric and edge input', () => {
  test('null, undefined and empty string are not treated as zero', () => {
    // Callers need to tell "nothing entered" from a real zero, so these must
    // not collapse into 0 — a dialog that reads 0 would enable its submit
    // button for an empty field.
    expect(displayAmountToQuota(null)).toBeNull()
    expect(displayAmountToQuota(undefined)).toBeNull()
    expect(displayAmountToQuota('')).toBeNull()
  })

  test('unparseable text yields null rather than silently becoming zero', () => {
    expect(displayAmountToQuota('abc')).toBeNull()
    expect(displayAmountToQuota(Number.NaN)).toBeNull()
    expect(displayAmountToQuota(Number.POSITIVE_INFINITY)).toBeNull()
  })

  test('an explicit zero is preserved', () => {
    expect(displayAmountToQuota(0)).toBe(0)
    expect(displayAmountToQuota('0')).toBe(0)
  })

  test('numeric strings are accepted, as they arrive from number inputs', () => {
    expect(displayAmountToQuota('2')).toBe(2 * QUOTA_PER_UNIT)
  })

  test('a negative amount keeps its sign through rounding', () => {
    expect(displayAmountToQuota(-2)).toBe(-2 * QUOTA_PER_UNIT)
  })
})

describe('round trip against the formatter', () => {
  // `abbreviate: false` is required: the formatter renders large amounts as
  // "1500k", and the "k" suffix is display-only — it is not parseable back.
  // That is a property of the formatter, not of the conversion under test.
  test.each([
    ['USD', {}],
    ['CNY', { usdExchangeRate: 7 }],
    ['TOKENS', {}],
  ] as const)('%s survives quota → display → quota', (type, overrides) => {
    setCurrency({ quotaDisplayType: type, ...overrides })
    const quota = 3 * QUOTA_PER_UNIT
    const displayed = formatQuotaWithCurrency(quota, {
      showSymbol: false,
      abbreviate: false,
    })
    const parsed = displayAmountToQuota(displayed.replaceAll(',', ''))
    expect(parsed).toBe(quota)
  })
})
