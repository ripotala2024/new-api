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
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { ScrollArea } from '@/components/ui/scroll-area'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  getAllUserTokensForDept,
  getTokenDeptTokens,
  updateTokenDeptTokens,
} from '../api'
import type { TokenDeptWithCount } from '../types'

type ManageKeysDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  dept: TokenDeptWithCount
}

export function TokenDeptsManageKeysDialog({
  open,
  onOpenChange,
  dept,
}: ManageKeysDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [filter, setFilter] = useState('')

  const membersQuery = useQuery({
    queryKey: ['token-dept-tokens', dept.id],
    queryFn: async () => {
      const res = await getTokenDeptTokens(dept.id)
      if (!res.success) throw new Error(res.message)
      return res.data ?? []
    },
    enabled: open,
  })

  const candidatesQuery = useQuery({
    queryKey: ['token-dept-candidates'],
    queryFn: getAllUserTokensForDept,
    enabled: open,
  })

  // Seed the selection from current membership each time the dialog opens.
  useEffect(() => {
    if (open && membersQuery.data) {
      setSelected(new Set(membersQuery.data.map((tk) => tk.id)))
      setFilter('')
    }
  }, [open, membersQuery.data])

  const candidates = useMemo(() => {
    const all = candidatesQuery.data ?? []
    const term = filter.trim().toLowerCase()
    if (!term) return all
    return all.filter((tk) => tk.name.toLowerCase().includes(term))
  }, [candidatesQuery.data, filter])

  const save = useMutation({
    mutationFn: async () => {
      const res = await updateTokenDeptTokens(dept.id, [...selected])
      if (!res.success) throw new Error(res.message)
      return res
    },
    onSuccess: () => {
      toast.success(t('Dept keys updated'))
      // Reassignment can change the source dept's used_quota too, so refresh the
      // whole list rather than just this dept.
      void queryClient.invalidateQueries({ queryKey: ['token-depts'] })
      void queryClient.invalidateQueries({ queryKey: ['token-dept-tokens'] })
      void queryClient.invalidateQueries({ queryKey: ['keys'] })
      onOpenChange(false)
    },
    onError: (error) =>
      toast.error(getServerErrorMessage(error) || t('Operation failed')),
  })

  const toggle = (id: number) => {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const isLoading = membersQuery.isPending || candidatesQuery.isPending
  const error = membersQuery.error ?? candidatesQuery.error

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-xl'>
        <DialogHeader>
          <DialogTitle className='break-all'>
            {t('Manage Dept Keys')} — {dept.name}
          </DialogTitle>
          <DialogDescription>
            {t(
              'Selected keys make up this dept. Unchecking a key removes it from the dept.'
            )}
          </DialogDescription>
        </DialogHeader>

        {isLoading && <LoadingState />}
        {error && (
          <ErrorState
            description={getServerErrorMessage(error)}
            onRetry={() => {
              void membersQuery.refetch()
              void candidatesQuery.refetch()
            }}
          />
        )}

        {!isLoading && !error && (
          <>
            <Input
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={t('Filter by name...')}
              aria-label={t('Filter by name...')}
            />
            <ScrollArea className='h-72 rounded-md border'>
              <div className='divide-y'>
                {candidates.length === 0 && (
                  <p className='text-muted-foreground p-4 text-sm'>
                    {t('No keys found')}
                  </p>
                )}
                {candidates.map((tk) => {
                  // A key already in ANOTHER dept: moving it here takes it away
                  // from that dept, so label it instead of silently reassigning.
                  // (The previous UI checked a `group_id` field that does not
                  // exist on the API response, so this hint never showed.)
                  const inOtherDept = tk.dept_id > 0 && tk.dept_id !== dept.id
                  const checked = selected.has(tk.id)
                  return (
                    <label
                      key={tk.id}
                      htmlFor={`dept-key-${tk.id}`}
                      className='hover:bg-muted/50 flex cursor-pointer items-center gap-3 p-3'
                    >
                      <Checkbox
                        id={`dept-key-${tk.id}`}
                        checked={checked}
                        onCheckedChange={() => toggle(tk.id)}
                      />
                      <div className='min-w-0 flex-1'>
                        <div className='flex items-center gap-2'>
                          <span className='truncate text-sm font-medium'>
                            {tk.name}
                          </span>
                          {inOtherDept && (
                            <StatusBadge
                              variant='warning'
                              label={t('In another dept')}
                            />
                          )}
                        </div>
                        <span className='text-muted-foreground text-xs'>
                          {tk.unlimited_quota
                            ? t('Unlimited')
                            : formatQuotaWithCurrency(tk.remain_quota)}
                        </span>
                      </div>
                    </label>
                  )
                })}
              </div>
            </ScrollArea>
            <p className='text-muted-foreground text-xs'>
              {t('{{count}} keys selected', { count: selected.size })}
            </p>
          </>
        )}

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => onOpenChange(false)}
            disabled={save.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            onClick={() => save.mutate()}
            disabled={save.isPending || isLoading || Boolean(error)}
          >
            {save.isPending ? t('Saving...') : t('Save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
