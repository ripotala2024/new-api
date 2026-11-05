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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Trans, useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { deleteTokenDept } from '../api'
import type { TokenDeptWithCount } from '../types'

type DeleteDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  dept: TokenDeptWithCount
}

export function TokenDeptsDeleteDialog({
  open,
  onOpenChange,
  dept,
}: DeleteDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const remove = useMutation({
    mutationFn: async () => {
      const res = await deleteTokenDept(dept.id)
      if (!res.success) throw new Error(res.message)
      return res
    },
    onSuccess: () => {
      toast.success(t('Dept deleted'))
      void queryClient.invalidateQueries({ queryKey: ['token-depts'] })
      // Keys lose their dept binding, so any key list in view is now stale.
      void queryClient.invalidateQueries({ queryKey: ['keys'] })
      onOpenChange(false)
    },
    onError: (error) =>
      toast.error(getServerErrorMessage(error) || t('Operation failed')),
  })

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      destructive
      isLoading={remove.isPending}
      title={t('Delete Dept')}
      desc={
        <span className='space-y-2'>
          <span className='block'>
            <Trans
              i18nKey='Delete dept <bold>{{name}}</bold>?'
              values={{ name: dept.name }}
              components={{ bold: <span className='font-semibold' /> }}
            />
          </span>
          {/* The keys survive; only the dept binding and its shared budget go
              away. Say so, otherwise this reads like it deletes the keys. */}
          <span className='text-muted-foreground block text-sm'>
            {t(
              'The {{count}} keys in this dept are not deleted. They keep their own quota and lose the shared dept budget.',
              { count: dept.token_count || 0 }
            )}
          </span>
        </span>
      }
      confirmText={t('Delete')}
      handleConfirm={() => remove.mutate()}
    />
  )
}
