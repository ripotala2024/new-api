import {createContext} from 'react'

type Currency = {Rate?: number; QuotaPerUnit?: number}
export const CurrencyContext = createContext<Currency | undefined>(undefined)
const formatter = new Intl.NumberFormat('zh-CN', {style: 'currency', currency: 'CNY', minimumFractionDigits: 2, maximumFractionDigits: 6})

const twoDecimals = new Intl.NumberFormat('zh-CN', {style: 'currency', currency: 'CNY', minimumFractionDigits: 2, maximumFractionDigits: 2})

function numeric(value: unknown): number | undefined {
  if ((typeof value !== 'number' && typeof value !== 'string') || value === '') return
  const number = Number(value)
  return Number.isFinite(number) ? number : undefined
}

export function usdCny(value: unknown, currency?: Currency, fixedTwoDecimals = false) {
  const amount = numeric(value)
  const rate = currency?.Rate ?? 6.9
  return amount === undefined || !Number.isFinite(amount * rate) ? '—' : (fixedTwoDecimals ? twoDecimals : formatter).format(amount * rate)
}

export function quotaCny(value: unknown, currency?: Currency, fixedTwoDecimals = false) {
  const amount = numeric(value)
  return amount === undefined ? '—' : usdCny(amount / (currency?.QuotaPerUnit ?? 500000), currency, fixedTwoDecimals)
}
