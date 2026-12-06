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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { getFreshAuthHeaders } from '@/lib/api'
import { ROLE } from '@/lib/roles'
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
  type Bill,
  type BillFile,
  type BillExportList,
  type BillExportRequest,
} from './model'
import { downloadBillFile } from './download'

function useBillQueryKey() {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sid = useAuthStore((state) => state.auth.session?.sid)
  const role = useAuthStore((state) => state.auth.user?.role)
  return ['bill-exports', userId, sid, role] as const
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
  const active = useRef<AbortController | null>(null)
  const [isPending, setPending] = useState(false)

  useEffect(() => () => active.current?.abort(), [])

  async function mutate({ billId, file }: { billId: string; file: BillFile }) {
    if (active.current) return
    const initial = useAuthStore.getState().auth
    const userId = initial.user?.id
    const sid = initial.session?.sid
    const role = initial.user?.role
    if (!userId || !sid || role == null || role < ROLE.ADMIN) {
      toast.error(t('Session expired!'))
      return
    }
    const controller = new AbortController()
    active.current = controller
    setPending(true)
    const sameSession = () => {
      const current = useAuthStore.getState().auth
      return current.user?.id === userId && current.session?.sid === sid &&
        current.user?.role === role
    }
    const unsubscribe = useAuthStore.subscribe(() => {
      if (!sameSession()) controller.abort()
    })
    try {
      await downloadBillFile({
        file,
        signal: controller.signal,
        issueTicket: () => createBillDownloadTicket(billId, file.id, controller.signal),
        authHeaders: getFreshAuthHeaders,
        assertSession: () => {
          if (!sameSession()) throw new Error('Session expired!')
        },
      })
    } catch (error) {
      if (!controller.signal.aborted && !(error instanceof Error && error.name === 'AbortError')) {
        // Do not show raw fetch errors, ticket paths or request config in a toast.
        if (error instanceof Error && error.message === 'Large bill downloads require a browser with direct file saving support') {
          toast.error(t('Large bill downloads require a browser with direct file saving support'))
        } else {
          toast.error(t('Failed to download bill file'))
        }
      }
    } finally {
      unsubscribe()
      active.current = null
      setPending(false)
    }
  }

  return { mutate, isPending }
}
