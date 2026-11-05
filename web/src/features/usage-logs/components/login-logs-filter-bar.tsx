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
import { useState, useEffect, useCallback } from 'react'
import { useQueryClient, useIsFetching } from '@tanstack/react-query'
import { useNavigate, getRouteApi } from '@tanstack/react-router'
import { type Table } from '@tanstack/react-table'
import { useTranslation } from 'react-i18next'
import { useIsAdmin } from '@/hooks/use-admin'
import { buildSearchParams } from '../lib/filter'
import { getDefaultTimeRange } from '../lib/utils'
import type { LoginLogFilters } from '../types'
import { CompactDateTimeRangePicker } from './compact-date-time-range-picker'
import {
  LogsFilterField,
  LogsFilterInput,
  LogsFilterToolbar,
} from './logs-filter-toolbar'

const route = getRouteApi('/_authenticated/usage-logs/$section')

interface LoginLogsFilterBarProps<TData> {
  table: Table<TData>
}

export function LoginLogsFilterBar<TData>(
  props: LoginLogsFilterBarProps<TData>
) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const searchParams = route.useSearch()
  const isAdmin = useIsAdmin()
  const fetchingLogs = useIsFetching({ queryKey: ['logs'] })

  const [filters, setFilters] = useState<LoginLogFilters>(() => {
    const { start, end } = getDefaultTimeRange()
    return { startTime: start, endTime: end }
  })

  useEffect(() => {
    const { start, end } = getDefaultTimeRange()
    setFilters({
      startTime: searchParams.startTime
        ? new Date(searchParams.startTime)
        : start,
      endTime: searchParams.endTime ? new Date(searchParams.endTime) : end,
      ...(searchParams.username
        ? { username: String(searchParams.username) }
        : {}),
      ...(searchParams.loginMethod
        ? { loginMethod: String(searchParams.loginMethod) }
        : {}),
      ...(searchParams.ip ? { ip: String(searchParams.ip) } : {}),
    })
  }, [
    searchParams.startTime,
    searchParams.endTime,
    searchParams.username,
    searchParams.loginMethod,
    searchParams.ip,
  ])

  const handleChange = useCallback(
    (field: keyof LoginLogFilters, value: Date | string | undefined) => {
      setFilters((prev) => ({ ...prev, [field]: value }))
    },
    []
  )

  const handleApply = useCallback(() => {
    const filterParams = buildSearchParams(filters, 'login')
    navigate({
      to: '/usage-logs/$section',
      params: { section: 'login' },
      search: {
        ...filterParams,
        page: 1,
      },
    })
    queryClient.invalidateQueries({ queryKey: ['logs'] })
  }, [filters, navigate, queryClient])

  const handleReset = useCallback(() => {
    const { start, end } = getDefaultTimeRange()
    setFilters({ startTime: start, endTime: end })
    navigate({
      to: '/usage-logs/$section',
      params: { section: 'login' },
      search: {
        page: 1,
        startTime: start.getTime(),
        endTime: end.getTime(),
      },
    })
    queryClient.invalidateQueries({ queryKey: ['logs'] })
  }, [navigate, queryClient])

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === 'Enter') handleApply()
    },
    [handleApply]
  )

  const dateRangeFilter = (
    <LogsFilterField wide>
      <CompactDateTimeRangePicker
        start={filters.startTime}
        end={filters.endTime}
        onChange={({ start, end }) => {
          handleChange('startTime', start)
          handleChange('endTime', end)
        }}
      />
    </LogsFilterField>
  )
  const usernameFilter = isAdmin ? (
    <LogsFilterField>
      <LogsFilterInput
        aria-label={t('Username')}
        placeholder={t('Username')}
        value={filters.username || ''}
        onChange={(e) => handleChange('username', e.target.value)}
        onKeyDown={handleKeyDown}
      />
    </LogsFilterField>
  ) : null
  const loginMethodFilter = (
    <LogsFilterField>
      <LogsFilterInput
        aria-label={t('Login Method')}
        placeholder={t('Login Method')}
        value={filters.loginMethod || ''}
        onChange={(e) => handleChange('loginMethod', e.target.value)}
        onKeyDown={handleKeyDown}
      />
    </LogsFilterField>
  )
  const ipFilter = (
    <LogsFilterField>
      <LogsFilterInput
        aria-label={t('IP')}
        placeholder={t('IP')}
        value={filters.ip || ''}
        onChange={(e) => handleChange('ip', e.target.value)}
        onKeyDown={handleKeyDown}
      />
    </LogsFilterField>
  )

  const hasActiveFilters = !!(filters.username || filters.loginMethod || filters.ip)
  const secondaryFilters = (
    <>
      {usernameFilter}
      {loginMethodFilter}
      {ipFilter}
    </>
  )

  return (
    <LogsFilterToolbar
      table={props.table}
      primaryFilters={
        <>
          {dateRangeFilter}
          {secondaryFilters}
        </>
      }
      mobilePinnedFilters={dateRangeFilter}
      mobileFilters={secondaryFilters}
      mobileFilterCount={
        [filters.username, filters.loginMethod, filters.ip].filter(Boolean)
          .length
      }
      hasActiveFilters={hasActiveFilters}
      onSearch={handleApply}
      searchLoading={fetchingLogs > 0}
      onReset={handleReset}
    />
  )
}
