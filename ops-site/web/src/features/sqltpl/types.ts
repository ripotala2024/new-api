import { describeError } from '../../lib/api'
import { formatDateTimeSeconds } from '../../lib/format'

// SQL 模板（/f/sqltpl/api/*）前后端共享类型与标准化工具。

export const SQLTPL_NAV_ID = 'sqltpl'
export const READONLY_TITLE = '只读权限，无法操作'

export type StationItem = {
  id: string
  name: string
}

export type StationsResponse = {
  stations?: StationItem[] | null
}

export type SqlParamSpec = {
  name: string
  type: string
  required?: boolean
  default?: unknown
  min?: number
  max?: number
  max_length?: number
  sensitive?: boolean
}

export type SqlTemplate = {
  id: number
  name: string
  db_op: string
  sql_text: string
  params: SqlParamSpec[]
  params_schema_raw: string
  description: string
  min_role: number
  allowed_ips: string[]
  enabled: boolean
  max_rows: number
  timeout_ms: number
  created_at: number
  updated_at: number
  raw: Record<string, unknown>
}

export type SqlTemplateUpsertPayload = {
  name: string
  db_op: 'query' | 'exec'
  sql_text: string
  params: SqlParamSpec[]
  description: string
  min_role: number
  allowed_ips: string[]
  enabled: boolean
  max_rows: number
  timeout_ms: number
}

export type SqlQueryResponse = {
  columns?: string[] | null
  rows?: unknown[][] | null
  row_count?: number
}

export type SqlQueryResult = {
  columns: string[]
  rows: unknown[][]
  row_count: number
  elapsed_ms: number
}

function pickProp(obj: Record<string, unknown>, ...keys: string[]): unknown {
  for (const key of keys) {
    if (obj[key] !== undefined && obj[key] !== null) return obj[key]
  }
  return undefined
}

function asString(value: unknown, fallback = ''): string {
  if (typeof value === 'string') return value
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  return fallback
}

function asNumber(value: unknown, fallback = 0): number {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string' && value.trim()) {
    const parsed = Number(value)
    if (Number.isFinite(parsed)) return parsed
  }
  return fallback
}

function asBoolean(value: unknown, fallback = false): boolean {
  if (typeof value === 'boolean') return value
  if (typeof value === 'number') return value !== 0
  if (typeof value === 'string') return value === 'true' || value === '1'
  return fallback
}

function parseParams(raw: unknown): { params: SqlParamSpec[]; rawText: string } {
  if (Array.isArray(raw)) {
    const list = raw.filter((item): item is SqlParamSpec => Boolean(item && typeof item === 'object'))
    return { params: list, rawText: JSON.stringify(list, null, 2) }
  }
  if (typeof raw === 'string' && raw.trim()) {
    try {
      const parsed: unknown = JSON.parse(raw)
      if (Array.isArray(parsed)) {
        const list = parsed.filter((item): item is SqlParamSpec => Boolean(item && typeof item === 'object'))
        return { params: list, rawText: JSON.stringify(list, null, 2) }
      }
    } catch {
      return { params: [], rawText: raw }
    }
    return { params: [], rawText: raw }
  }
  return { params: [], rawText: '[]' }
}

function parseStringList(raw: unknown): string[] {
  if (Array.isArray(raw)) {
    return raw.map((item) => asString(item).trim()).filter(Boolean)
  }
  if (typeof raw === 'string' && raw.trim()) {
    try {
      const parsed: unknown = JSON.parse(raw)
      if (Array.isArray(parsed)) {
        return parsed.map((item) => asString(item).trim()).filter(Boolean)
      }
    } catch {
      return raw
        .split(/[\n,]+/)
        .map((item) => item.trim())
        .filter(Boolean)
    }
  }
  return []
}

// 兼容 snake_case 与 PascalCase 上游模板返回体。
export function normalizeTemplate(input: unknown): SqlTemplate {
  const obj = input && typeof input === 'object' ? (input as Record<string, unknown>) : {}
  const paramsRaw = pickProp(obj, 'params', 'Params', 'params_schema', 'ParamsSchema')
  const { params, rawText } = parseParams(paramsRaw)
  return {
    id: asNumber(pickProp(obj, 'id', 'Id', 'ID')),
    name: asString(pickProp(obj, 'name', 'Name')),
    db_op: asString(pickProp(obj, 'db_op', 'DbOp')),
    sql_text: asString(pickProp(obj, 'sql_text', 'SqlText', 'SQLText')),
    params,
    params_schema_raw: rawText,
    description: asString(pickProp(obj, 'description', 'Description')),
    min_role: asNumber(pickProp(obj, 'min_role', 'MinRole')),
    allowed_ips: parseStringList(pickProp(obj, 'allowed_ips', 'AllowedIPs')),
    enabled: asBoolean(pickProp(obj, 'enabled', 'Enabled')),
    max_rows: asNumber(pickProp(obj, 'max_rows', 'MaxRows')),
    timeout_ms: asNumber(pickProp(obj, 'timeout_ms', 'TimeoutMs')),
    created_at: asNumber(pickProp(obj, 'created_at', 'CreatedAt')),
    updated_at: asNumber(pickProp(obj, 'updated_at', 'UpdatedAt')),
    raw: obj,
  }
}

export function extractTemplates(payload: unknown): SqlTemplate[] {
  if (Array.isArray(payload)) return payload.map(normalizeTemplate)
  if (payload && typeof payload === 'object') {
    const record = payload as Record<string, unknown>
    const list = record.data ?? record.items
    if (Array.isArray(list)) return list.map(normalizeTemplate)
  }
  return []
}

export function extractSingleTemplate(payload: unknown): { template: SqlTemplate; raw: unknown } {
  if (payload && typeof payload === 'object') {
    const record = payload as Record<string, unknown>
    const inner = record.data ?? record
    return { template: normalizeTemplate(inner), raw: inner }
  }
  return { template: normalizeTemplate({}), raw: payload }
}

// 根据模板名称前缀推导分类（如 report.xxx → report，channels_xxx → channels）。
export function templateCategory(name: string): string {
  const dot = name.indexOf('.')
  if (dot > 0) return name.slice(0, dot)
  const under = name.indexOf('_')
  if (under > 0) return name.slice(0, under)
  return '其他'
}

export function roleLabel(role: number): string {
  if (role >= 100) return `${role}（超管）`
  if (role >= 10) return `${role}（管理员）`
  if (role > 0) return `${role}（普通用户）`
  return String(role)
}

export function formatTemplateTime(value: number): string {
  if (!value || value <= 0) return '—'
  // model.SqlTemplate 落毫秒时间戳，兼容秒级。
  const seconds = value > 1e11 ? Math.floor(value / 1000) : value
  return formatDateTimeSeconds(seconds)
}

// 把模板中的 @param 占位符替换为只读控制台可执行的 SQL 字面量。
export function renderSqlWithParams(sqlText: string, params: SqlParamSpec[], values: Record<string, string>): string {
  if (!params.length) return sqlText
  let result = sqlText
  const sorted = [...params].sort((a, b) => b.name.length - a.name.length)
  for (const spec of sorted) {
    if (!spec.name) continue
    const rawVal = values[spec.name]
    const effective = rawVal !== undefined ? rawVal : spec.default !== undefined && spec.default !== null ? String(spec.default) : ''
    let literal: string
    const type = (spec.type || 'string').toLowerCase()
    if (type === 'int' || type === 'int64' || type === 'float' || type === 'timestamp') {
      const trimmed = effective.trim()
      literal = trimmed !== '' && Number.isFinite(Number(trimmed)) ? trimmed : '0'
    } else if (type === 'bool') {
      const lower = effective.trim().toLowerCase()
      literal = lower === 'true' || lower === '1' ? 'true' : 'false'
    } else {
      literal = `'${effective.replaceAll("'", "''")}'`
    }
    const escapedName = spec.name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    result = result.replace(new RegExp(`@${escapedName}\\b`, 'g'), () => literal)
  }
  return result
}

export function formatCell(value: unknown): string {
  if (value === null || value === undefined) return ''
  if (typeof value === 'object') {
    try {
      return JSON.stringify(value)
    } catch {
      return String(value)
    }
  }
  return String(value)
}

export function rowsToObjects(columns: string[], rows: unknown[][]): Array<Record<string, unknown>> {
  const uniqueCols = columns.length > 0 && new Set(columns).size === columns.length
  return rows.map((row) => {
    const obj: Record<string, unknown> = {}
    row.forEach((cell, idx) => {
      const key = uniqueCols && columns[idx] ? columns[idx] : columns[idx] ? `${columns[idx]}_${idx}` : `col_${idx}`
      obj[key] = cell
    })
    return obj
  })
}

export function rowsToTsv(columns: string[], rows: unknown[][]): string {
  const clean = (cell: unknown) => formatCell(cell).replaceAll('\t', ' ').replaceAll('\n', ' ')
  const lines: string[] = []
  if (columns.length) lines.push(columns.map(clean).join('\t'))
  for (const row of rows) {
    lines.push(row.map(clean).join('\t'))
  }
  return lines.join('\n')
}

export function unwrapErrorMessage(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  if (trimmed.startsWith('{') && trimmed.endsWith('}')) {
    try {
      const parsed = JSON.parse(trimmed) as { message?: unknown; error?: unknown }
      const nested = parsed.message ?? parsed.error
      if (typeof nested === 'string' && nested.trim()) return nested.trim()
    } catch {
      // 保留原始文本
    }
  }
  return raw
}

export function formatUpstreamError(error: unknown): string {
  return unwrapErrorMessage(describeError(error))
}
