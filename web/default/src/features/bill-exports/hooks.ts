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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useAuthStore } from '@/stores/auth-store'

import {
  billCoverageWarning,
  billErrorMessage,
  cancelBillExport,
  createBillDownloadTicket,
  createBillExport,
  getBillExport,
  getBillExports,
  regenerateBillExport,
  retryBillExport,
} from './api'
import {
  isBillActive,
  sameOriginDownloadUrl,
  type Bill,
  type BillExportList,
  type BillExportRequest,
} from './model'

function useBillQueryKey() {
  const userId = useAuthStore((state) => state.auth.user?.id)
  return ['bill-exports', userId] as const
}

function replaceBill(
  list: BillExportList | undefined,
  bill: Bill
): BillExportList | undefined {
  if (!list) return list
  const exists = list.items.some((item) => item.id === bill.id)
  return {
    ...list,
    items: exists
      ? list.items.map((item) => (item.id === bill.id ? bill : item))
      : [bill, ...list.items],
  }
}

function useBillMutation<T>(
  action: (request: T) => Promise<Bill>,
  successMessage: string
) {
  const queryClient = useQueryClient()
  const queryKey = useBillQueryKey()
  const { t } = useTranslation()

  return useMutation({
    mutationFn: action,
    onSuccess: (bill) => {
      queryClient.setQueryData<BillExportList>(queryKey, (current) =>
        replaceBill(current, bill)
      )
      queryClient.setQueryData([...queryKey, bill.id], bill)
      void queryClient.invalidateQueries({ queryKey })
      toast.success(t(successMessage))
    },
    onError: (error) => {
      if (!billCoverageWarning(error)) toast.error(t(billErrorMessage(error, 'Failed to update bill')))
    },
  })
}

export function useBillExports() {
  const queryKey = useBillQueryKey()
  return useQuery({
    queryKey,
    queryFn: getBillExports,
    retry: false,
    refetchInterval: (query) =>
      query.state.data?.items?.some(isBillActive) ? 3000 : false,
  })
}

export function useBillExport(id: string, enabled: boolean) {
  const queryKey = useBillQueryKey()
  return useQuery({
    queryKey: [...queryKey, id],
    queryFn: () => getBillExport(id),
    enabled: enabled && id.length > 0,
    retry: false,
    refetchInterval: (query) =>
      query.state.data && isBillActive(query.state.data) ? 3000 : false,
  })
}

export function useCreateBillExport() {
  const queryClient = useQueryClient()
  const queryKey = useBillQueryKey()
  const { t } = useTranslation()

  return useMutation({
    mutationFn: (request: BillExportRequest) => createBillExport(request),
    onSuccess: (result) => {
      const bill = result.bill
      if (bill) {
        queryClient.setQueryData<BillExportList>(queryKey, (current) =>
          replaceBill(current, bill)
        )
        queryClient.setQueryData([...queryKey, bill.id], bill)
      }
      void queryClient.invalidateQueries({ queryKey })
      if (result.outcome === 'conflict') {
        toast.warning(result.message || t('Another bill is already running'))
        return
      }
      toast.success(
        t(result.outcome === 'reused' ? 'Existing bill reused' : 'Bill created')
      )
    },
    onError: (error) => {
      if (!billCoverageWarning(error)) toast.error(t(billErrorMessage(error, 'Failed to create bill')))
    },
  })
}

export function useCancelBillExport() {
  return useBillMutation(cancelBillExport, 'Bill cancellation requested')
}

type BillRestartRequest = { id: string; confirmRetainedFrom?: number }

export function useRetryBillExport() {
  return useBillMutation(
    ({ id, confirmRetainedFrom }: BillRestartRequest) => retryBillExport(id, confirmRetainedFrom),
    'Bill retry started'
  )
}

export function useRegenerateBillExport() {
  return useBillMutation(
    ({ id, confirmRetainedFrom }: BillRestartRequest) => regenerateBillExport(id, confirmRetainedFrom),
    'Bill regeneration started'
  )
}

export function useDownloadBillFile() {
  const { t } = useTranslation()

  return useMutation({
    mutationFn: ({ billId, fileId }: { billId: string; fileId: string }) =>
      createBillDownloadTicket(billId, fileId),
    onSuccess: (ticket) => {
      const url = typeof ticket.url === 'string' && sameOriginDownloadUrl(ticket.url)
      if (!url) {
        toast.error(t('The download address is invalid'))
        return
      }
      window.location.assign(url)
    },
    onError: (error) => {
      toast.error(t(billErrorMessage(error, 'Failed to prepare download')))
    },
  })
}
