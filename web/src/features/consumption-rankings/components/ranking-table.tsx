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

import { Badge } from '@/components/ui/badge'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatQuotaWithCurrency } from '@/lib/currency'

import type { RankingItem, RankingScope } from '../types'

type RankingTableProps = {
  rows: RankingItem[]
  scope: RankingScope
  showTokenDetail: boolean
  showErrorDetail: boolean
}

const compactNumber = (value: number | undefined) =>
  new Intl.NumberFormat(undefined, { notation: 'compact' }).format(value ?? 0)

/** Medal colours for the top three, matching the previous implementation. */
const MEDAL_CLASSES = [
  'bg-[#FFD700] text-black',
  'bg-[#C0C0C0] text-black',
  'bg-[#CD7F32] text-white',
]

export function RankingTable(props: RankingTableProps) {
  const { t } = useTranslation()
  const showId = props.scope === 'user' || props.scope === 'channel'
  const showOwner = props.scope === 'token'

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className='w-20'>{t('Rank')}</TableHead>
          {showId && <TableHead className='w-20'>{t('ID')}</TableHead>}
          <TableHead>{t('Name')}</TableHead>
          {showOwner && <TableHead>{t('Owner')}</TableHead>}
          {showOwner && <TableHead>{t('Group')}</TableHead>}
          <TableHead className='text-right'>{t('Spend')}</TableHead>
          <TableHead className='text-right'>{t('Total tokens')}</TableHead>
          {props.showTokenDetail && (
            <>
              <TableHead className='text-right'>{t('Input')}</TableHead>
              <TableHead className='text-right'>{t('Output')}</TableHead>
              <TableHead className='text-right'>{t('Cache read')}</TableHead>
              <TableHead className='text-right'>{t('Cache write')}</TableHead>
            </>
          )}
          <TableHead className='text-right'>{t('Requests')}</TableHead>
          <TableHead className='text-right'>{t('Error rate')}</TableHead>
          {props.showErrorDetail && (
            <>
              <TableHead className='text-right'>
                {t('Retry succeeded')}
              </TableHead>
              <TableHead className='text-right'>{t('Retry failed')}</TableHead>
              <TableHead className='text-right'>{t('Direct errors')}</TableHead>
            </>
          )}
          <TableHead className='text-right'>{t('Avg latency')}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {props.rows.map((item, index) => (
          <TableRow key={`${props.scope}-${item.id}-${item.name}`}>
            <TableCell>
              {index < 3 ? (
                <Badge
                  className={MEDAL_CLASSES[index]}
                  data-slot='ranking-medal'
                >
                  {index + 1}
                </Badge>
              ) : (
                <span className='text-muted-foreground tabular-nums'>
                  {index + 1}
                </span>
              )}
            </TableCell>
            {showId && (
              <TableCell className='tabular-nums'>{item.id}</TableCell>
            )}
            <TableCell className='max-w-56 truncate' title={item.name}>
              {item.name}
            </TableCell>
            {showOwner && <TableCell>{item.user_name || '-'}</TableCell>}
            {showOwner && <TableCell>{item.group || '-'}</TableCell>}
            <TableCell className='text-right tabular-nums'>
              {formatQuotaWithCurrency(item.quota)}
            </TableCell>
            <TableCell className='text-right tabular-nums'>
              {compactNumber(item.total_tokens)}
            </TableCell>
            {props.showTokenDetail && (
              <>
                <TableCell className='text-right tabular-nums'>
                  {compactNumber(item.prompt_tokens)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {compactNumber(item.completion_tokens)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {compactNumber(item.cache_tokens)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {compactNumber(item.cache_creation_tokens)}
                </TableCell>
              </>
            )}
            <TableCell className='text-right tabular-nums'>
              {compactNumber(item.request_count)}
            </TableCell>
            <TableCell className='text-right tabular-nums'>
              {`${(item.error_rate ?? 0).toFixed(2)}%`}
            </TableCell>
            {props.showErrorDetail && (
              <>
                <TableCell className='text-right tabular-nums'>
                  {compactNumber(item.retry_success_count)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {compactNumber(item.retry_failed_count)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {compactNumber(item.direct_error_count)}
                </TableCell>
              </>
            )}
            <TableCell className='text-right tabular-nums'>
              {`${(item.avg_use_time ?? 0).toFixed(2)}s`}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
