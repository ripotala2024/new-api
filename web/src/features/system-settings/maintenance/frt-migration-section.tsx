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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Play } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { StaticDataTable } from '@/components/data-table'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  executeFrtMigrationWeek,
  getFrtMigrationStatus,
  getFrtMigrationWeeks,
} from '../api'
import { SettingsSection } from '../components/settings-section'
import type {
  FrtMigrationWeek,
  FrtMigrationWeekStatus,
} from '../types'

const POLL_INTERVAL_MS = 2000
const IDLE_WEEK_NO = -1

const WEEKS_QUERY_KEY = ['system-settings', 'frt-migration', 'weeks'] as const
const STATUS_QUERY_KEY = ['system-settings', 'frt-migration', 'status'] as const

const WEEK_STATUS_LABEL: Record<FrtMigrationWeekStatus, string> = {
  completed: 'Completed',
  partial: 'Partially completed',
  no_data: 'No data',
  pending: 'Not started',
}

const WEEK_STATUS_VARIANT: Record<
  FrtMigrationWeekStatus,
  'secondary' | 'outline' | 'warning'
> = {
  completed: 'secondary',
  partial: 'warning',
  no_data: 'outline',
  pending: 'outline',
}

const WEEK_STATUS_CLASS_NAME: Record<FrtMigrationWeekStatus, string> = {
  completed:
    'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300',
  partial: '',
  no_data: 'text-muted-foreground',
  pending: '',
}

const MIGRATION_CAVEATS = [
  'Only a PostgreSQL log database is supported.',
  'Only one week can be migrated at a time.',
  'Each week takes roughly 1-3 minutes.',
  'Indexes are built with CONCURRENTLY, so normal writes are never blocked.',
  'Re-running a completed week is safe: the migration is idempotent.',
  'Prefer running migrations outside of peak hours.',
]

/**
 * The FRT migration module of the operations settings. It backfills the
 * `frt_ms` and `stream_error` materialized columns one week at a time.
 *
 * Both the list and the execute endpoint answer HTTP 200 with
 * `success: false` when the log database is not PostgreSQL, so an unsupported
 * deployment must surface the server's message rather than an empty table.
 */
export function FrtMigrationSection() {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const [startingWeekNo, setStartingWeekNo] = useState<number | null>(null)

  const weeksQuery = useQuery({
    queryKey: WEEKS_QUERY_KEY,
    queryFn: async () => {
      const res = await getFrtMigrationWeeks()
      // `success: false` here means "this deployment cannot migrate", which is
      // a state to render, not a request failure. Throwing would collapse it
      // into a generic error and hide the reason.
      if (!res.success) {
        return { weeks: [], unsupportedReason: res.message ?? '' }
      }
      return {
        weeks: Array.isArray(res.data) ? res.data : [],
        unsupportedReason: '',
      }
    },
    retry: false,
  })

  const statusQuery = useQuery({
    queryKey: STATUS_QUERY_KEY,
    queryFn: getFrtMigrationStatus,
    retry: false,
    // On the first render `query.state.data` is undefined; an optional-chained
    // comparison against IDLE_WEEK_NO would be true and poll forever.
    refetchInterval: (query) => {
      const data = query.state.data
      const running = data ? data.runningWeekNo !== IDLE_WEEK_NO : false
      return running || startingWeekNo !== null ? POLL_INTERVAL_MS : false
    },
    refetchIntervalInBackground: false,
  })

  const runningWeekNo = statusQuery.data?.runningWeekNo ?? IDLE_WEEK_NO
  const runningStatus = statusQuery.data?.status ?? ''
  const runningProgress = statusQuery.data?.progress ?? 0
  const isIdle = runningWeekNo === IDLE_WEEK_NO

  // The poller owns the hand-off back to the list: once the server reports idle
  // again, the week rows (status, index presence) need to be re-read.
  useEffect(() => {
    if (startingWeekNo === null || !statusQuery.data || !isIdle) return
    setStartingWeekNo(null)
    void queryClient.invalidateQueries({ queryKey: WEEKS_QUERY_KEY })
  }, [isIdle, queryClient, startingWeekNo, statusQuery.data])

  const handleExecute = async (weekNo: number) => {
    if (!isIdle) {
      toast.warning(
        t('Week {{weekNo}} is still running. Wait for it to finish.', {
          weekNo: runningWeekNo,
        })
      )
      return
    }

    setStartingWeekNo(weekNo)
    try {
      const res = await executeFrtMigrationWeek(weekNo)
      if (!res.success) {
        setStartingWeekNo(null)
        handleServerError(res, t('Failed to start the migration'))
        return
      }
      // The server assigns runningWeekNo under its mutex before answering, so
      // this is the server's committed state, not an optimistic guess. Seeding
      // it keeps the cached pre-request snapshot (still idle) from tripping the
      // completion effect above before the first poll lands.
      queryClient.setQueryData(STATUS_QUERY_KEY, {
        success: true,
        runningWeekNo: weekNo,
        status: 'starting',
        progress: 0,
      })
      toast.success(
        res.message ??
          t('Migration for week {{weekNo}} started.', { weekNo })
      )
    } catch (error) {
      setStartingWeekNo(null)
      handleServerError(error, t('Failed to start the migration'))
    }
  }

  const weeks = weeksQuery.data?.weeks ?? []
  const unsupportedReason = weeksQuery.data?.unsupportedReason ?? ''
  const completedCount = weeks.filter((w) => w.status === 'completed').length
  const totalCount = weeks.length
  const completionRate =
    totalCount > 0 ? Math.round((completedCount / totalCount) * 100) : 0

  const renderWeekStatus = (week: FrtMigrationWeek) => {
    if (week.weekNo === runningWeekNo) {
      // `failed` is held for 3 seconds by the server before it clears
      // runningWeekNo, which is the only window in which a failure is visible.
      if (runningStatus === 'failed') {
        return (
          <Badge variant='destructive'>{t('Migration failed')}</Badge>
        )
      }
      return (
        <Badge
          variant='secondary'
          className='bg-sky-50 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300'
        >
          {t('Running')} {runningProgress}%
        </Badge>
      )
    }

    const label = WEEK_STATUS_LABEL[week.status]
    return (
      <Badge
        variant={WEEK_STATUS_VARIANT[week.status]}
        className={WEEK_STATUS_CLASS_NAME[week.status]}
      >
        {label ? t(label) : week.status}
      </Badge>
    )
  }

  const columns = [
    {
      id: 'weekNo',
      // Not t('Week') — that key is already translated as "this week".
      header: t('Week number'),
      className: 'w-[120px]',
      cell: (week: FrtMigrationWeek) => (
        <span className='font-medium'>
          {t('Week {{weekNo}}', { weekNo: week.weekNo })}
        </span>
      ),
    },
    {
      id: 'range',
      header: t('Time range'),
      className: 'w-[240px]',
      cell: (week: FrtMigrationWeek) => (
        <span className='text-muted-foreground tabular-nums'>
          {week.weekStart} ~ {week.weekEnd}
        </span>
      ),
    },
    {
      id: 'recordCount',
      header: t('Records'),
      className: 'w-[140px]',
      cell: (week: FrtMigrationWeek) => (
        <span className='tabular-nums'>
          {t('{{rows}} rows', {
            rows: formatNumber(week.recordCount, toIntlLocale(i18n.language)),
          })}
        </span>
      ),
    },
    {
      id: 'status',
      header: t('Status'),
      className: 'w-[180px]',
      cell: renderWeekStatus,
    },
    {
      id: 'actions',
      header: t('Actions'),
      className: 'w-[140px]',
      cell: (week: FrtMigrationWeek) => {
        const isRunningThisWeek = week.weekNo === runningWeekNo
        const disabled =
          week.status === 'completed' ||
          week.status === 'no_data' ||
          !isIdle ||
          startingWeekNo !== null

        return (
          <Button
            type='button'
            size='sm'
            disabled={disabled}
            onClick={() => void handleExecute(week.weekNo)}
          >
            <Play data-icon='inline-start' className='size-3.5' />
            {isRunningThisWeek ? t('Running') : t('Migrate')}
          </Button>
        )
      },
    },
  ]

  return (
    <SettingsSection title={t('Database migration')}>
      <div className='flex min-w-0 flex-col gap-6'>
        {unsupportedReason && (
          <Alert>
            <AlertTriangle aria-hidden='true' />
            <AlertDescription>{unsupportedReason}</AlertDescription>
          </Alert>
        )}

        <div className='flex flex-col gap-2'>
          <h4 className='text-sm font-medium'>{t('About this migration')}</h4>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Each week of log data is backfilled into the frt_ms (first response time) and stream_error materialized columns, and the matching index is created. Statistics read only those columns and no longer parse the other JSON field, so until a week is migrated its first-token and stream-error numbers are under-counted.'
            )}
          </p>
        </div>

        <div className='flex flex-col gap-2'>
          <div className='flex items-center justify-between gap-3 text-sm'>
            <span className='font-medium'>{t('Overall progress')}</span>
            <span className='text-muted-foreground tabular-nums'>
              {t('{{completed}} of {{total}} weeks', {
                completed: completedCount,
                total: totalCount,
              })}
            </span>
          </div>
          <Progress value={completionRate} aria-label={t('Overall progress')} />
        </div>

        <div className='flex flex-col gap-2'>
          <h4 className='text-sm font-medium'>{t('Before you start')}</h4>
          <ul className='text-muted-foreground list-disc space-y-1 pl-5 text-sm'>
            {MIGRATION_CAVEATS.map((caveat) => (
              <li key={caveat}>{t(caveat)}</li>
            ))}
          </ul>
        </div>

        {weeksQuery.isLoading ? (
          <div className='space-y-2'>
            <Skeleton className='h-9 w-full rounded-md' />
            <Skeleton className='h-9 w-full rounded-md' />
            <Skeleton className='h-9 w-full rounded-md' />
          </div>
        ) : (
          <StaticDataTable
            columns={columns}
            data={weeks}
            getRowKey={(week) => week.weekNo}
            empty={weeks.length === 0}
            emptyContent={t('No weeks need migrating.')}
            tableClassName='min-w-[820px]'
          />
        )}
      </div>
    </SettingsSection>
  )
}
