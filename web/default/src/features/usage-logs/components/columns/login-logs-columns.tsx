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
/* eslint-disable react-refresh/only-export-components */
import type { ColumnDef } from '@tanstack/react-table'
import { useTranslation } from 'react-i18next'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import { formatTimestampToDate } from '@/lib/format'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { parseLogOther } from '../../lib'
import { renderAuditContent } from '../../lib/format'
import type { LoginLog } from '../../types'

export function useLoginLogsColumns(isAdmin: boolean): ColumnDef<LoginLog>[] {
  const { t } = useTranslation()
  const columns: ColumnDef<LoginLog>[] = [
    {
      accessorKey: 'created_at',
      header: t('Time'),
      cell: ({ row }) => (
        <span className='truncate font-mono text-xs tabular-nums'>
          {formatTimestampToDate(row.getValue('created_at') as number, 'seconds')}
        </span>
      ),
      size: 180,
    },
  ]

  if (isAdmin) {
    columns.push({
      accessorKey: 'username',
      header: t('User'),
      cell: ({ row }) => {
        const username = (row.getValue('username') as string) || '-'
        return (
          <div className='flex items-center gap-2'>
            <Avatar className='size-6 text-[10px]'>
              <AvatarFallback style={getUserAvatarStyle(username)}>
                {getUserAvatarFallback(username)}
              </AvatarFallback>
            </Avatar>
            <span className='truncate'>{username}</span>
          </div>
        )
      },
      size: 160,
    })
  }

  columns.push(
    {
      accessorKey: 'login_method',
      header: t('Login Method'),
      cell: ({ row }) => {
        const method = (row.getValue('login_method') as string) || '-'
        return (
          <Badge variant='secondary' className='font-mono text-[11px]'>
            {method}
          </Badge>
        )
      },
      size: 140,
    },
    {
      accessorKey: 'ip',
      header: t('IP'),
      cell: ({ row }) => {
        const ip = (row.getValue('ip') as string) || '-'
        return <span className='font-mono text-xs'>{ip}</span>
      },
      size: 140,
    },
    {
      accessorKey: 'content',
      header: t('Details'),
      cell: ({ row }) => {
        const log = row.original
        const other = parseLogOther(log.other)
        const localized = renderAuditContent(other, t)
        const userAgent = other?.user_agent
        return (
          <div className='flex min-w-0 flex-col gap-0.5'>
            <span className='truncate text-xs'>
              {localized || log.content || '—'}
            </span>
            {userAgent ? (
              <span
                className='text-muted-foreground/60 truncate text-[11px]'
                title={userAgent}
              >
                {userAgent}
              </span>
            ) : null}
          </div>
        )
      },
      size: 320,
    }
  )

  return columns
}
