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
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { formatQuotaWithCurrency } from '@/lib/currency'

import type { TokenDeptWithCount } from '../types'
import { TokenDeptRowActions } from './token-depts-row-actions'
import { TokenDeptUsageCell } from './token-dept-usage-cell'

export function useTokenDeptsColumns(): ColumnDef<TokenDeptWithCount>[] {
  const { t } = useTranslation()

  return useMemo<ColumnDef<TokenDeptWithCount>[]>(
    () => [
      {
        accessorKey: 'name',
        header: t('Dept Name'),
        cell: ({ row }) => (
          <span className='font-medium'>{row.original.name}</span>
        ),
        size: 180,
        meta: { mobileTitle: true },
      },
      {
        accessorKey: 'quota_limit',
        header: t('Quota Limit'),
        cell: ({ row }) => {
          // 0 is the backend's unlimited sentinel, not a zero budget.
          if (!row.original.quota_limit) {
            return <StatusBadge variant='neutral' label={t('Unlimited')} />
          }
          return (
            <span className='tabular-nums'>
              {formatQuotaWithCurrency(row.original.quota_limit)}
            </span>
          )
        },
        enableSorting: false,
        meta: { label: t('Quota Limit') },
      },
      {
        accessorKey: 'used_quota',
        header: t('Used Quota'),
        cell: ({ row }) => (
          <span className='tabular-nums'>
            {formatQuotaWithCurrency(row.original.used_quota || 0)}
          </span>
        ),
        enableSorting: false,
        meta: { label: t('Used Quota') },
      },
      {
        id: 'usage',
        header: t('Quota usage'),
        cell: ({ row }) => (
          <TokenDeptUsageCell
            usedQuota={row.original.used_quota}
            quotaLimit={row.original.quota_limit}
          />
        ),
        enableSorting: false,
        meta: { label: t('Quota usage') },
      },
      {
        accessorKey: 'model_limits',
        header: t('Model Limits'),
        cell: ({ row }) => {
          const { model_limits_enabled, model_limits } = row.original
          const models = model_limits
            ? model_limits.split(',').filter(Boolean)
            : []
          if (!model_limits_enabled || models.length === 0) {
            return <StatusBadge variant='neutral' label={t('No Limit')} />
          }
          return (
            <StatusBadge
              variant='blue'
              label={t('{{count}} models', { count: models.length })}
              copyText={models.join(', ')}
            />
          )
        },
        enableSorting: false,
        meta: { label: t('Model Limits') },
      },
      {
        accessorKey: 'status',
        header: t('Status'),
        cell: ({ row }) =>
          row.original.status === 1 ? (
            <StatusBadge variant='success' label={t('Enabled')} />
          ) : (
            <StatusBadge variant='neutral' label={t('Disabled')} />
          ),
        enableSorting: false,
        meta: { label: t('Status') },
      },
      {
        accessorKey: 'token_count',
        header: t('Key Count'),
        cell: ({ row }) => (
          <span className='tabular-nums'>{row.original.token_count || 0}</span>
        ),
        enableSorting: false,
        meta: { label: t('Key Count') },
      },
      {
        id: 'actions',
        cell: ({ row }) => <TokenDeptRowActions row={row} />,
        enableSorting: false,
        enableHiding: false,
      },
    ],
    [t]
  )
}
