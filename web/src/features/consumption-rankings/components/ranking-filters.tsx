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

For commercial licensing, please contact support@quantumnous.com
*/
import { useTranslation } from 'react-i18next'

import { DateTimePicker } from '@/components/datetime-picker'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect } from '@/components/ui/native-select'

import type { LocalFilters } from '../lib/query'
import {
  RANKING_LIMITS,
  USERNAME_FILTER_SCOPES,
  type RankingPeriod,
  type RankingScope,
} from '../types'

const PERIOD_OPTIONS: Array<{ value: RankingPeriod; labelKey: string }> = [
  { value: 'today', labelKey: 'Today' },
  { value: 'week', labelKey: 'This week' },
  { value: 'month', labelKey: 'This month' },
  { value: 'last7', labelKey: 'Last 7 days' },
  { value: 'last30', labelKey: 'Last 30 days' },
  { value: 'last90', labelKey: 'Last 90 days' },
  { value: 'last180', labelKey: 'Last 180 days' },
  { value: 'all', labelKey: 'All time' },
  { value: 'custom', labelKey: 'Custom range' },
]

const ERROR_RATE_OPTIONS = [0, 5, 10, 20, 50]

type RankingFiltersProps = {
  scope: RankingScope
  period: RankingPeriod
  limit: number
  customRange: [Date | null, Date | null] | null
  usernameInput: string
  localFilters: LocalFilters
  isAdmin: boolean
  onPeriodChange: (period: RankingPeriod) => void
  onLimitChange: (limit: number) => void
  onCustomRangeChange: (range: [Date | null, Date | null] | null) => void
  onUsernameInputChange: (value: string) => void
  /** Commits the username to the query; only on Enter or blur. */
  onUsernameCommit: () => void
  onLocalFiltersChange: (filters: LocalFilters) => void
}

export function RankingFilters(props: RankingFiltersProps) {
  const { t } = useTranslation()
  const showUsernameFilter =
    props.isAdmin && USERNAME_FILTER_SCOPES.includes(props.scope)

  return (
    <div className='flex flex-wrap items-end gap-3'>
      <div className='space-y-1.5'>
        <Label htmlFor='ranking-period'>{t('Period')}</Label>
        <NativeSelect
          id='ranking-period'
          value={props.period}
          onChange={(event) =>
            props.onPeriodChange(event.target.value as RankingPeriod)
          }
        >
          {PERIOD_OPTIONS.map((option) => (
            <option key={option.value} value={option.value}>
              {t(option.labelKey)}
            </option>
          ))}
        </NativeSelect>
      </div>

      {props.period === 'custom' && (
        <div className='flex flex-wrap items-end gap-2'>
          <div className='space-y-1.5'>
            <Label>{t('From')}</Label>
            <DateTimePicker
              value={props.customRange?.[0] ?? undefined}
              onChange={(date) =>
                props.onCustomRangeChange([
                  date ?? null,
                  props.customRange?.[1] ?? null,
                ])
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('To')}</Label>
            <DateTimePicker
              value={props.customRange?.[1] ?? undefined}
              onChange={(date) =>
                props.onCustomRangeChange([
                  props.customRange?.[0] ?? null,
                  date ?? null,
                ])
              }
            />
          </div>
        </div>
      )}

      <div className='space-y-1.5'>
        <Label htmlFor='ranking-limit'>{t('Rows')}</Label>
        <NativeSelect
          id='ranking-limit'
          value={String(props.limit)}
          onChange={(event) => props.onLimitChange(Number(event.target.value))}
        >
          {RANKING_LIMITS.map((value) => (
            <option key={value} value={value}>
              {t('Top {{count}}', { count: value })}
            </option>
          ))}
        </NativeSelect>
      </div>

      {showUsernameFilter && (
        <div className='space-y-1.5'>
          <Label htmlFor='ranking-username'>{t('Owner username')}</Label>
          {/*
           * Committed on Enter/blur only, never per keystroke. Rankings are a
           * server-side aggregation behind a semaphore of RankingMaxConcurrent
           * (2); typing-triggered queries saturate it and stall the page.
           * Do not turn this into a live-filtered or debounced input.
           */}
          <Input
            id='ranking-username'
            value={props.usernameInput}
            placeholder={t('Exact or partial username')}
            onChange={(event) =>
              props.onUsernameInputChange(event.target.value)
            }
            onBlur={props.onUsernameCommit}
            onKeyDown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault()
                props.onUsernameCommit()
              }
            }}
          />
        </div>
      )}

      {/* Everything below narrows the rows already fetched, instantly. */}
      <div className='space-y-1.5'>
        <Label htmlFor='ranking-name'>{t('Search name')}</Label>
        <Input
          id='ranking-name'
          value={props.localFilters.name}
          onChange={(event) =>
            props.onLocalFiltersChange({
              ...props.localFilters,
              name: event.target.value,
            })
          }
        />
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='ranking-error-rate'>{t('Error rate')}</Label>
        <NativeSelect
          id='ranking-error-rate'
          value={String(props.localFilters.minErrorRate)}
          onChange={(event) =>
            props.onLocalFiltersChange({
              ...props.localFilters,
              minErrorRate: Number(event.target.value),
            })
          }
        >
          {ERROR_RATE_OPTIONS.map((value) => (
            <option key={value} value={value}>
              {value === 0 ? t('Any') : `> ${value}%`}
            </option>
          ))}
        </NativeSelect>
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='ranking-min-quota'>{t('Min spend')}</Label>
        <Input
          id='ranking-min-quota'
          type='number'
          min={0}
          step='any'
          value={props.localFilters.minQuota}
          onChange={(event) =>
            props.onLocalFiltersChange({
              ...props.localFilters,
              minQuota: event.target.value,
            })
          }
        />
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='ranking-min-requests'>{t('Min requests')}</Label>
        <Input
          id='ranking-min-requests'
          type='number'
          min={0}
          step={1}
          value={props.localFilters.minRequests}
          onChange={(event) =>
            props.onLocalFiltersChange({
              ...props.localFilters,
              minRequests: event.target.value,
            })
          }
        />
      </div>
    </div>
  )
}
