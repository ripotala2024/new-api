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

import { diagnoseAllTokenDepts } from '../api'
import { parseDiagnoseIssue } from '../lib/diagnose'
import { DiagnoseWarningList } from './diagnose-warning-list'

type DiagnoseAllDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function TokenDeptsDiagnoseAllDialog({
  open,
  onOpenChange,
}: DiagnoseAllDialogProps) {
  const { t } = useTranslation()

  const { data, isPending, error, refetch } = useQuery({
    queryKey: ['token-depts-diagnose-all'],
    queryFn: async () => {
      const res = await diagnoseAllTokenDepts()
      if (!res.success) throw new Error(res.message)
      return res.data ?? []
    },
    enabled: open,
  })

  const problemDepts = (data ?? []).filter((d) => d.has_issues)

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-2xl'>
        <DialogHeader>
          <DialogTitle>{t('Diagnose All Depts')}</DialogTitle>
          <DialogDescription>
            {t('Scans every dept and lists the ones with conflicts.')}
          </DialogDescription>
        </DialogHeader>

        {isPending && <LoadingState />}
        {error && (
          <ErrorState
            description={getServerErrorMessage(error)}
            onRetry={() => void refetch()}
          />
        )}

        {!isPending && !error && (
          <ScrollArea className='max-h-[60vh]'>
            <div className='space-y-4 pr-3'>
              {problemDepts.length === 0 && (
                <div className='text-muted-foreground flex items-center gap-2 text-sm'>
                  <CheckCircle2 className='text-success size-4' />
                  {t('No issues found')}
                </div>
              )}

              {problemDepts.map((dept) => (
                <section
                  key={dept.dept_id}
                  className='space-y-2 rounded-md border p-3'
                >
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <h3 className='text-sm font-medium break-all'>
                      {dept.dept_name}
                    </h3>
                    <StatusBadge
                      variant='warning'
                      label={t('{{count}} issues', {
                        count: dept.issue_count,
                      })}
                    />
                  </div>

                  {/* This endpoint flattens warnings to strings, so parse them
                      back into the structured shape the renderer expects. */}
                  <DiagnoseWarningList
                    warnings={(dept.dept_issues ?? []).map(parseDiagnoseIssue)}
                  />

                  {(dept.token_issues ?? []).map((tk) => (
                    <div
                      key={tk.token_id}
                      className='border-muted space-y-1.5 border-l-2 pl-3'
                    >
                      <div className='flex flex-wrap items-center gap-2'>
                        <span className='text-sm break-all'>
                          {tk.token_name}
                        </span>
                        <StatusBadge
                          variant='neutral'
                          label={tk.token_group}
                        />
                      </div>
                      <DiagnoseWarningList
                        warnings={(tk.issues ?? []).map(parseDiagnoseIssue)}
                      />
                    </div>
                  ))}
                </section>
              ))}
            </div>
          </ScrollArea>
        )}
      </DialogContent>
    </Dialog>
  )
}
