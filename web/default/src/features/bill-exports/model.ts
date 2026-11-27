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
export const BILL_TIME_ZONE = 'Asia/Shanghai'
export const BILL_DATE_PATTERN = /^\d{4}-\d{2}-\d{2}$/

export type BillStatus =
  | 'pending'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'canceled'

export type BillPhase =
  | 'pending'
  | 'checking'
  | 'extracting'
  | 'generating'
  | 'validating'
  | 'packaging'
  | 'completed'

export type BillFileKind =
  | 'summary'
  | 'detail'
  | 'archive'
  | 'manifest'
  | 'readme'

export interface BillFile {
  id: string
  kind: BillFileKind
  name: string
  date?: string
  part?: number
  rows?: number
  bytes: number
  expires_at: number
}

export interface Bill {
  id: string
  status: BillStatus
  phase: BillPhase
  start_date: string
  end_date: string
  user_id?: number
  token_id?: number
  group?: string
  source: string
  created_at: number
  created_by: number
  snapshot_at?: number
  version: number
  current_date?: string
  days_completed: number
  total_days: number
  rows_processed: number
  error?: string
  open_period: boolean
  incomplete_before?: number
  expired: boolean
  cancel_requested: boolean
  files: BillFile[]
}

export interface BillExportList {
  enabled: boolean
  unavailable_reason?: string
  source: string
  start_date: string
  end_date: string
  items: Bill[]
}

export interface BillExportRequest {
  start_date: string
  end_date: string
  user_id?: number
  token_id?: number
  group?: string
  confirm_retained_from?: number
}

export interface BillCoverageWarning {
  retained_from: number
  incomplete_before: number
}

export interface ApiEnvelope<T> {
  success: boolean
  message?: string
  code?: string
  data?: T
}

export interface DownloadTicket {
  url: string
}

export interface BillExportFormValues {
  startDate: string
  endDate: string
  userId: string
  tokenId: string
  group: string
}

export type BillCreateOutcome = 'created' | 'reused' | 'conflict'

export interface BillCreateResult {
  outcome: BillCreateOutcome
  bill?: Bill
  message?: string
}

export interface BeijingDateParts {
  year: number
  month: number
  day: number
}

export function getBeijingDateParts(now = new Date()): BeijingDateParts {
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone: BILL_TIME_ZONE,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(now)
  const value = (type: Intl.DateTimeFormatPartTypes) =>
    Number(parts.find((part) => part.type === type)?.value)

  return { year: value('year'), month: value('month'), day: value('day') }
}

export function formatBillDate(parts: BeijingDateParts): string {
  const month = String(parts.month).padStart(2, '0')
  const day = String(parts.day).padStart(2, '0')
  return `${parts.year}-${month}-${day}`
}

export function parseBillDate(value: string): BeijingDateParts | null {
  if (!BILL_DATE_PATTERN.test(value)) return null
  const [year, month, day] = value.split('-').map(Number)
  const candidate = new Date(Date.UTC(year, month - 1, day))
  if (
    candidate.getUTCFullYear() !== year ||
    candidate.getUTCMonth() !== month - 1 ||
    candidate.getUTCDate() !== day
  ) {
    return null
  }
  return { year, month, day }
}

export function compareBillDates(left: string, right: string): number {
  return left < right ? -1 : left > right ? 1 : 0
}

/** Inclusive count of Beijing calendar dates. Returns null for invalid ranges. */
export function countInclusiveDays(startDate: string, endDate: string): number | null {
  const start = parseBillDate(startDate)
  const end = parseBillDate(endDate)
  if (!start || !end || compareBillDates(startDate, endDate) > 0) return null
  const startUtc = Date.UTC(start.year, start.month - 1, start.day)
  const endUtc = Date.UTC(end.year, end.month - 1, end.day)
  return Math.round((endUtc - startUtc) / 86_400_000) + 1
}

export function currentBeijingMonth(now = new Date()): {
  startDate: string
  endDate: string
} {
  const today = getBeijingDateParts(now)
  const lastDay = new Date(Date.UTC(today.year, today.month, 0)).getUTCDate()
  return {
    startDate: formatBillDate({ ...today, day: 1 }),
    endDate: formatBillDate({ ...today, day: lastDay }),
  }
}

export function isCurrentBeijingMonth(
  startDate: string,
  endDate: string,
  now = new Date()
): boolean {
  const current = currentBeijingMonth(now)
  return Boolean(
    parseBillDate(startDate) &&
      parseBillDate(endDate) &&
      startDate <= endDate &&
      startDate <= current.endDate &&
      endDate >= current.startDate
  )
}

export function defaultBillForm(
  list: Pick<BillExportList, 'start_date' | 'end_date'>
): BillExportFormValues {
  return {
    startDate: list.start_date,
    endDate: list.end_date,
    userId: '',
    tokenId: '',
    group: '',
  }
}

export function buildBillExportRequest(
  values: BillExportFormValues
): { request?: BillExportRequest; error?: string } {
  if (!parseBillDate(values.startDate) || !parseBillDate(values.endDate)) {
    return { error: 'Enter a valid billing period' }
  }
  if (compareBillDates(values.startDate, values.endDate) > 0) {
    return { error: 'The end date must be on or after the start date' }
  }

  const request: BillExportRequest = {
    start_date: values.startDate,
    end_date: values.endDate,
  }
  const userId = parseOptionalId(values.userId)
  if (userId.error) return { error: userId.error }
  if (userId.value !== undefined) request.user_id = userId.value

  const tokenId = parseOptionalId(values.tokenId, 'Enter a valid token ID')
  if (tokenId.error) return { error: tokenId.error }
  if (tokenId.value !== undefined) request.token_id = tokenId.value

  const group = values.group.trim()
  if (group) request.group = group
  return { request }
}

function parseOptionalId(
  value: string,
  invalidMessage = 'Enter a valid user ID'
): { value?: number; error?: string } {
  const trimmed = value.trim()
  if (!trimmed) return {}
  if (!/^[1-9]\d*$/.test(trimmed)) return { error: invalidMessage }
  const parsed = Number(trimmed)
  if (!Number.isSafeInteger(parsed)) return { error: invalidMessage }
  return { value: parsed }
}

export function isBillActive(bill: Pick<Bill, 'status'>): boolean {
  return bill.status === 'pending' || bill.status === 'running'
}

export function billProgressPercent(
  bill: Pick<Bill, 'days_completed' | 'total_days' | 'status'>
): number {
  if (bill.status === 'succeeded') return 100
  if (bill.total_days <= 0) return 0
  return Math.min(100, Math.max(0, (bill.days_completed / bill.total_days) * 100))
}

export function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B'
  if (bytes < 1024) return `${Math.floor(bytes)} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB']
  let value = bytes / 1024
  let unit = units[0]
  for (let index = 0; index < units.length; index += 1) {
    unit = units[index]
    if (value < 1024 || index === units.length - 1) break
    value /= 1024
  }
  return `${value >= 10 ? value.toFixed(0) : value.toFixed(1)} ${unit}`
}

export function formatUnixTime(value: number | undefined): string {
  if (value == null || !Number.isFinite(value) || value <= 0) return ''
  return new Intl.DateTimeFormat('sv-SE', {
    timeZone: BILL_TIME_ZONE,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  }).format(new Date(value * 1000))
}

export function isDownloadExpired(expiresAt: number, now = Date.now()): boolean {
  return expiresAt * 1000 <= now
}

/** Only accept a root-relative URL; the server-issued ticket stays on this origin. */
export function sameOriginDownloadUrl(url: string): string | null {
  if (!url.startsWith('/') || url.startsWith('//') || /[\\\\\u0000-\u001f\u007f]/.test(url)) {
    return null
  }
  try {
    const base = 'https://bill-download.invalid'
    return new URL(url, base).origin === base ? url : null
  } catch {
    return null
  }
}
