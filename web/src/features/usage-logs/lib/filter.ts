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
import dayjs from '@/lib/dayjs'

import { LOG_CATEGORY_LABELS } from '../constants'
import type {
  LogCategory,
  LogFilters,
  CommonLogFilters,
  DrawingLogFilters,
  TaskLogFilters,
  LoginLogFilters,
} from '../types'

const rollingRange = (minutes: number) => (now: ReturnType<typeof dayjs>) => ({
  start: now.subtract(minutes, 'minute').toDate(),
  end: now.toDate(),
})

export const LOG_DATE_PRESETS = {
  '5m': { label: '5 minutes', range: rollingRange(5) },
  '30m': { label: '30 minutes', range: rollingRange(30) },
  '1h': { label: '1 hour', range: rollingRange(60) },
  '3h': { label: '3 hours', range: rollingRange(180) },
  '12h': { label: '12 hours', range: rollingRange(720) },
  '24h': { label: '24 Hours', range: rollingRange(1440) },
  '2d': { label: '2 Days', range: rollingRange(2880) },
  yesterday: {
    label: 'Yesterday',
    range: (now: ReturnType<typeof dayjs>) => {
      const date = now.subtract(1, 'day')
      return { start: date.startOf('day').toDate(), end: date.endOf('day').toDate() }
    },
  },
  today: {
    label: 'Today',
    range: (now: ReturnType<typeof dayjs>) => ({
      start: now.startOf('day').toDate(),
      end: now.toDate(),
    }),
  },
  '7d': { label: '7 Days', range: rollingRange(7 * 1440) },
  week: {
    label: 'This week',
    range: (now: ReturnType<typeof dayjs>) => ({
      start: now.startOf('week').toDate(),
      end: now.endOf('week').toDate(),
    }),
  },
  '30d': { label: '30 Days', range: rollingRange(30 * 1440) },
  month: {
    label: 'Current month',
    range: (now: ReturnType<typeof dayjs>) => ({
      start: now.startOf('month').toDate(),
      end: now.endOf('month').toDate(),
    }),
  },
} as const

export type LogDatePreset = keyof typeof LOG_DATE_PRESETS
export const LOG_DATE_PRESET_VALUES = Object.keys(LOG_DATE_PRESETS) as LogDatePreset[]
export const DEFAULT_LOG_DATE_PRESET: LogDatePreset = '1h'

export function resolveLogDatePreset(preset: LogDatePreset): { start: Date; end: Date } {
  return LOG_DATE_PRESETS[preset].range(dayjs())
}

// ============================================================================
// Filter Building Functions
// ============================================================================

/**
 * Build search params from filters based on log category
 */
export function buildSearchParams(
  filters: LogFilters,
  logCategory: LogCategory
): Record<string, unknown> {
  const baseParams: Record<string, unknown> = {
    ...(filters.startTime && { startTime: filters.startTime.getTime() }),
    ...(filters.endTime && { endTime: filters.endTime.getTime() }),
    ...(filters.channel && { channel: filters.channel }),
  }

  switch (logCategory) {
    case 'common': {
      const commonFilters = filters as CommonLogFilters
      return {
        ...baseParams,
        ...(commonFilters.model && { model: commonFilters.model }),
        ...(commonFilters.token && { token: commonFilters.token }),
        ...(commonFilters.group && { group: commonFilters.group }),
        ...(commonFilters.username && { username: commonFilters.username }),
        ...(commonFilters.ip && { ip: commonFilters.ip }),
        ...(commonFilters.requestId && { requestId: commonFilters.requestId }),
        ...(commonFilters.upstreamRequestId && {
          upstreamRequestId: commonFilters.upstreamRequestId,
        }),
      }
    }
    case 'drawing': {
      const drawingFilters = filters as DrawingLogFilters
      return {
        ...baseParams,
        ...(drawingFilters.mjId && { filter: drawingFilters.mjId }),
      }
    }
    case 'task': {
      const taskFilters = filters as TaskLogFilters
      return {
        ...baseParams,
        ...(taskFilters.taskId && { filter: taskFilters.taskId }),
      }
    }
    case 'login': {
      const loginFilters = filters as LoginLogFilters
      return {
        ...baseParams,
        ...(loginFilters.username && { username: loginFilters.username }),
        ...(loginFilters.loginMethod && {
          loginMethod: loginFilters.loginMethod,
        }),
        ...(loginFilters.ip && { ip: loginFilters.ip }),
      }
    }
    default:
      return baseParams
  }
}

/**
 * Get log category display name
 */
export function getLogCategoryLabel(category: LogCategory): string {
  return LOG_CATEGORY_LABELS[category]
}
