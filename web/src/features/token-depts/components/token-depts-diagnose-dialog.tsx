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
import { CheckCircle2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { ScrollArea } from '@/components/ui/scroll-area'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { diagnoseTokenDept } from '../api'
import type { TokenDeptWithCount } from '../types'
import { DiagnoseWarningList } from './diagnose-warning-list'

type DiagnoseDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  dept: TokenDeptWithCount
}

function ModelList({ label, models }: { label: string; models: string[] }) {
  const { t } = useTranslation()
  return (
    <div className='space-y-1'>
      <p className='text-muted-foreground text-xs font-medium'>{label}</p>
      {models.length === 0 ? (
        <p className='text-muted-foreground text-xs'>{t('None')}</p>
      ) : (
        <p className='font-mono text-xs break-all'>{models.join(', ')}</p>
      )}
    </div>
  )
}

export function TokenDeptsDiagnoseDialog({
  open,
  onOpenChange,
  dept,
}: DiagnoseDialogProps) {
  const { t } = useTranslation()

  const { data, isPending, error, refetch } = useQuery({
    queryKey: ['token-dept-diagnose', dept.id],
    queryFn: async () => {
      const res = await diagnoseTokenDept(dept.id)
      if (!res.success) throw new Error(res.message)
      return res.data
    },
    enabled: open,
  })

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-2xl'>
        <DialogHeader>
          <DialogTitle className='break-all'>
            {t('Diagnose')} — {dept.name}
          </DialogTitle>
          <DialogDescription>
            {t(
              'Checks each key in this dept for model and quota conflicts with the dept settings.'
            )}
          </DialogDescription>
        </DialogHeader>

        {isPending && <LoadingState />}
        {error && (
          <ErrorState
            description={getServerErrorMessage(error)}
            onRetry={() => void refetch()}
          />
        )}

        {!isPending && !error && data && (
          <ScrollArea className='max-h-[60vh]'>
            <div className='space-y-4 pr-3'>
              {!data.has_issues && (
                <div className='text-muted-foreground flex items-center gap-2 text-sm'>
                  <CheckCircle2 className='text-success size-4' />
                  {t('No issues found')}
                </div>
              )}

              <section className='space-y-2 rounded-md border p-3'>
                <div className='flex items-center justify-between gap-2'>
                  <h3 className='text-sm font-medium'>{t('Dept Settings')}</h3>
                  <StatusBadge
                    variant={data.dept_model_limit_enabled ? 'blue' : 'neutral'}
                    label={
                      data.dept_model_limit_enabled
                        ? t('Model Limits')
                        : t('No Limit')
                    }
                  />
                </div>
                <ModelList
                  label={t('Dept Models')}
                  models={data.dept_models ?? []}
                />
                <DiagnoseWarningList warnings={data.dept_warnings ?? []} />
              </section>

              {(data.token_results ?? []).map((tk) => (
                <section
                  key={tk.token_id}
                  className='space-y-2 rounded-md border p-3'
                >
                  <div className='flex flex-wrap items-center gap-2'>
                    <h3 className='text-sm font-medium break-all'>
                      {tk.token_name}
                    </h3>
                    <StatusBadge variant='neutral' label={tk.token_group} />
                  </div>
                  <ModelList
                    label={t('Effective Models')}
                    models={tk.effective_models ?? []}
                  />
                  <DiagnoseWarningList warnings={tk.warnings ?? []} />
                </section>
              ))}
            </div>
          </ScrollArea>
        )}
      </DialogContent>
    </Dialog>
  )
}
