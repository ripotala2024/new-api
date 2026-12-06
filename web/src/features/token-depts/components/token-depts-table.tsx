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
import { useQuery } from '@tanstack/react-query'
import { getRouteApi } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getTokenDepts } from '../api'
import { useTokenDeptsColumns } from './token-depts-columns'

const route = getRouteApi('/_authenticated/token-depts/')

export function TokenDeptsTable() {
  const { t } = useTranslation()
  const columns = useTokenDeptsColumns()
  const search = route.useSearch()
  const navigate = route.useNavigate()

  const { pagination, onPaginationChange, ensurePageInRange } =
    useTableUrlState({
      search,
      navigate,
      pagination: { defaultPage: 1, defaultPageSize: 20 },
      globalFilter: { enabled: false },
      columnFilters: [],
    })

  const { data, isLoading, isFetching } = useQuery({
    queryKey: [
      'token-depts',
      pagination.pageIndex + 1,
      pagination.pageSize,
    ],
    queryFn: async () =>
      requireServerSuccess(
        await getTokenDepts({
          p: pagination.pageIndex + 1,
          page_size: pagination.pageSize,
        })
      ),
  })

  const { table } = useDataTable({
    data: data?.data?.items ?? [],
    columns,
    pagination,
    onPaginationChange,
    manualPagination: true,
    totalCount: data?.data?.total ?? 0,
    ensurePageInRange,
  })

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={isLoading}
      isFetching={isFetching}
      emptyTitle={t('No Depts Found')}
      emptyDescription={t(
        'No key depts yet. Create one to group keys and share a quota budget.'
      )}
      skeletonKeyPrefix='token-depts-skeleton'
      applyHeaderSize
    />
  )
}
