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
import { safeJsonParse } from '../utils/json-parser'

/**
 * Per-model completion-ratio metadata, synthesised by the backend rather than
 * stored as an option row.
 *
 * `GetOptions` builds it from the eight ratio option keys and resolves each
 * model through `ratio_setting.GetCompletionRatioInfo`
 * (`controller/option.go:106`). `locked` means the completion ratio is pinned
 * by a hardcoded table in `getHardcodedCompletionModelRatio`, so anything an
 * admin types into the completion field is ignored at settlement time.
 *
 * This is read-only. It must never be written back: there is no
 * `CompletionRatioMeta` row to update.
 */
export type CompletionRatioInfo = {
  /** The effective completion ratio the backend will use. */
  ratio: string
  /** True when the ratio is pinned by the backend and cannot be overridden. */
  locked: boolean
}

export type CompletionRatioMetaMap = Record<string, CompletionRatioInfo>

const EMPTY_INFO: CompletionRatioInfo = { ratio: '', locked: false }

/**
 * Normalise one raw entry.
 *
 * Deliberately lenient about the ratio's type: the backend marshals it from a
 * `float64`, so it arrives as a number, but a hand-edited option row or a
 * future revision could hand us a string. `locked` is the field that gates the
 * UI, so an unparseable ratio must still preserve it rather than discarding
 * the whole entry.
 */
function normalizeInfo(raw: unknown): CompletionRatioInfo {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return EMPTY_INFO
  }

  const entry = raw as { ratio?: unknown; locked?: unknown }
  const locked = entry.locked === true

  if (typeof entry.ratio === 'number' && Number.isFinite(entry.ratio)) {
    return { ratio: String(entry.ratio), locked }
  }
  if (typeof entry.ratio === 'string' && entry.ratio.trim() !== '') {
    return { ratio: entry.ratio.trim(), locked }
  }
  return { ratio: '', locked }
}

/**
 * Parse the `CompletionRatioMeta` option value into a lookup map.
 *
 * Returns an empty map for missing or malformed input. A throw here would take
 * down the whole pricing editor, which is a far worse outcome than losing the
 * lock indicators, so parsing stays non-fatal.
 */
export function parseCompletionRatioMeta(
  value: string | undefined | null
): CompletionRatioMetaMap {
  const parsed = safeJsonParse<Record<string, unknown>>(value, {
    fallback: {},
    context: 'completion ratio meta',
  })

  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return {}
  }

  const result: CompletionRatioMetaMap = {}
  for (const [model, raw] of Object.entries(parsed)) {
    result[model] = normalizeInfo(raw)
  }
  return result
}

/**
 * Look up one model's metadata.
 *
 * Unknown models fall back to "not locked": the backend only emits entries for
 * models that appear in the ratio maps, and treating an absent entry as locked
 * would wrongly disable the field for every newly added model.
 */
export function getCompletionRatioInfo(
  meta: CompletionRatioMetaMap,
  model: string
): CompletionRatioInfo {
  return meta[model] ?? EMPTY_INFO
}
