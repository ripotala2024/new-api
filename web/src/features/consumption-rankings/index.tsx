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
import { useQuery } from '@tanstack/react-query'
import { Download, Loader2 } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from '@/components/ui/empty'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getCurrencyDisplay } from '@/lib/currency'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  RankingBusyError,
  exportConsumptionRankingCsv,
  getConsumptionRanking,
} from './api'
import { RankingFilters } from './components/ranking-filters'
import { RankingTable } from './components/ranking-table'
import {
  EMPTY_LOCAL_FILTERS,
  applyLocalFilters,
  buildRankingQueryParams,
  canQueryRanking,
  hasUsableCustomRange,
  type LocalFilters,
} from './lib/query'
import {
  ADMIN_SCOPES,
  EXPORTABLE_SCOPES,
  SELF_SCOPES,
  type RankingPeriod,
  type RankingScope,
} from './types'

const SCOPE_LABELS: Record<RankingScope, string> = {
  user: 'Users',
  token: 'API keys',
  group: 'Groups',
  model: 'Models',
  channel: 'Channels',
}

/** Today 00:00:00 – 23:59:59, so switching to custom yields data immediately. */
const defaultCustomRange = (): [Date, Date] => {
  const now = new Date()
  return [
    new Date(now.getFullYear(), now.getMonth(), now.getDate(), 0, 0, 0),
    new Date(now.getFullYear(), now.getMonth(), now.getDate(), 23, 59, 59),
  ]
}

export function ConsumptionRankings() {
  const { t } = useTranslation()
  const userRole = useAuthStore((state) => state.auth.user?.role)
  const isAdmin = Boolean(userRole && userRole >= ROLE.ADMIN)
  const scopes = isAdmin ? ADMIN_SCOPES : SELF_SCOPES

  const [scope, setScope] = useState<RankingScope>(scopes[0])
  const [period, setPeriod] = useState<RankingPeriod>('today')
  const [limit, setLimit] = useState(50)
  const [customRange, setCustomRange] = useState<
    [Date | null, Date | null] | null
  >(defaultCustomRange)
  const [usernameInput, setUsernameInput] = useState('')
  const [username, setUsername] = useState('')
  const [localFilters, setLocalFilters] =
    useState<LocalFilters>(EMPTY_LOCAL_FILTERS)
  const [showTokenDetail, setShowTokenDetail] = useState(false)
  const [showErrorDetail, setShowErrorDetail] = useState(false)
  const [exporting, setExporting] = useState(false)

  // Clear the username filter when moving to a scope that does not accept it,
  // otherwise a stale value suggests a filter that is no longer applied.
  useEffect(() => {
    if (scope === 'user') {
      setUsernameInput('')
      setUsername('')
    }
  }, [scope])

  const params = useMemo(
    () =>
      buildRankingQueryParams({
        scope,
        period,
        limit,
        customRange,
        username,
        isAdmin,
      }),
    [scope, period, limit, customRange, username, isAdmin]
  )

  const canQuery = canQueryRanking(period, customRange)

  const rankingQuery = useQuery({
    queryKey: ['consumption-ranking', params, isAdmin],
    queryFn: () => getConsumptionRanking(params, isAdmin),
    enabled: canQuery,
    retry: false,
  })

  const busy = rankingQuery.error instanceof RankingBusyError
  // `success: false` arrives with HTTP 200 (controller/ranking.go:255), so it
  // has to be read off the payload rather than caught as a request failure.
  const serverMessage =
    rankingQuery.data && !rankingQuery.data.success
      ? rankingQuery.data.message || t('Failed to load rankings')
      : undefined

  const { config: currency } = getCurrencyDisplay()
  const rows = useMemo(
    () =>
      applyLocalFilters(
        rankingQuery.data?.success ? (rankingQuery.data.data ?? []) : [],
        localFilters,
        currency.quotaPerUnit
      ),
    [rankingQuery.data, localFilters, currency.quotaPerUnit]
  )

  const handlePeriodChange = (next: RankingPeriod) => {
    // Restore a usable window when returning to custom after clearing it;
    // otherwise the switch lands on an empty range, issues no query, and the
    // page silently keeps showing the previous period's data.
    if (next === 'custom' && !hasUsableCustomRange(customRange)) {
      setCustomRange(defaultCustomRange())
    }
    setPeriod(next)
  }

  const handleExport = async () => {
    if (exporting) return
    setExporting(true)
    try {
      const { limit: _ignored, include_models: _alsoIgnored, ...rest } = params
      const blob = await exportConsumptionRankingCsv(rest)
      const url = window.URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      // Scope goes in the filename: all four exportable dimensions produce a
      // file, and identical names are indistinguishable in a download folder.
      link.download = `ranking_${scope}_export.csv`
      document.body.appendChild(link)
      link.click()
      link.remove()
      window.URL.revokeObjectURL(url)
    } catch (error) {
      toast.error(
        error instanceof RankingBusyError
          ? t('The ranking service is busy. Try again in a moment.')
          : t('Export failed')
      )
    } finally {
      setExporting(false)
    }
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Consumption rankings')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {EXPORTABLE_SCOPES.includes(scope) && (
          <Button
            variant='outline'
            onClick={handleExport}
            disabled={exporting || !canQuery}
          >
            {exporting ? <Loader2 className='animate-spin' /> : <Download />}
            {t('Export CSV')}
          </Button>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-4'>
          <Tabs
            value={scope}
            onValueChange={(value) => setScope(value as RankingScope)}
          >
            <TabsList>
              {scopes.map((value) => (
                <TabsTrigger key={value} value={value}>
                  {t(SCOPE_LABELS[value])}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>

          <RankingFilters
            scope={scope}
            period={period}
            limit={limit}
            customRange={customRange}
            usernameInput={usernameInput}
            localFilters={localFilters}
            isAdmin={isAdmin}
            onPeriodChange={handlePeriodChange}
            onLimitChange={setLimit}
            onCustomRangeChange={setCustomRange}
            onUsernameInputChange={setUsernameInput}
            onUsernameCommit={() => setUsername(usernameInput)}
            onLocalFiltersChange={setLocalFilters}
          />

          <div className='flex flex-wrap items-center gap-6'>
            <div className='flex items-center gap-2'>
              <Switch
                id='ranking-token-detail'
                checked={showTokenDetail}
                onCheckedChange={setShowTokenDetail}
              />
              <Label htmlFor='ranking-token-detail'>
                {t('Token breakdown')}
              </Label>
            </div>
            <div className='flex items-center gap-2'>
              <Switch
                id='ranking-error-detail'
                checked={showErrorDetail}
                onCheckedChange={setShowErrorDetail}
              />
              <Label htmlFor='ranking-error-detail'>
                {t('Error breakdown')}
              </Label>
            </div>
          </div>

          {period === 'all' && isAdmin && (
            <Alert data-slot='ranking-all-notice'>
              <AlertDescription className='text-xs'>
                {t(
                  'When the log table is very large, the backend narrows "All time" to the last 180 days to keep the query responsive.'
                )}
              </AlertDescription>
            </Alert>
          )}

          {busy && (
            <Alert data-slot='ranking-busy'>
              <AlertDescription className='flex flex-wrap items-center gap-3 text-xs'>
                {t(
                  'The ranking service is handling other queries right now. This is temporary.'
                )}
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => rankingQuery.refetch()}
                >
                  {t('Retry')}
                </Button>
              </AlertDescription>
            </Alert>
          )}

          {serverMessage && (
            <Alert variant='destructive' data-slot='ranking-error'>
              <AlertDescription className='text-xs'>
                {serverMessage}
              </AlertDescription>
            </Alert>
          )}

          {!canQuery && (
            <Empty className='border'>
              <EmptyHeader>
                <EmptyTitle>{t('Pick a date range')}</EmptyTitle>
                <EmptyDescription>
                  {t(
                    'Set both the start and end of the custom range to load rankings.'
                  )}
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}

          {canQuery && rankingQuery.isPending && (
            <div className='text-muted-foreground flex items-center gap-2 py-8 text-sm'>
              <Loader2 className='size-4 animate-spin' />
              {t('Loading rankings...')}
            </div>
          )}

          {canQuery &&
            !rankingQuery.isPending &&
            !busy &&
            !serverMessage &&
            rows.length === 0 && (
              <Empty className='border'>
                <EmptyHeader>
                  <EmptyTitle>{t('No ranking data')}</EmptyTitle>
                  <EmptyDescription>
                    {t('No consumption was recorded for this period.')}
                  </EmptyDescription>
                </EmptyHeader>
              </Empty>
            )}

          {rows.length > 0 && (
            <RankingTable
              rows={rows}
              scope={scope}
              showTokenDetail={showTokenDetail}
              showErrorDetail={showErrorDetail}
            />
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
