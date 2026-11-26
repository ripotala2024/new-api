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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import { billCoverageWarning } from '../api'
import { useCreateBillExport } from '../hooks'
import {
  buildBillExportRequest,
  countInclusiveDays,
  defaultBillForm,
  isCurrentBeijingMonth,
  type BillCoverageWarning,
  type BillExportFormValues,
  type BillExportRequest,
  type BillExportList,
} from '../model'
import { BillCoverageDialog } from './bill-coverage-dialog'

export function BillExportForm({ list }: { list: BillExportList }) {
  const { t } = useTranslation()
  const createBill = useCreateBillExport()
  const [partial, setPartial] = useState<{ warning: BillCoverageWarning; request: BillExportRequest } | null>(null)
  const [values, setValues] = useState<BillExportFormValues>(() => defaultBillForm(list))

  const validation = buildBillExportRequest(values)
  const currentMonth = isCurrentBeijingMonth(values.startDate, values.endDate)
  const disabled = !list.enabled || createBill.isPending

  function update(field: keyof BillExportFormValues, value: string) {
    setValues((current) => ({ ...current, [field]: value }))
  }

  function submitRequest(request: BillExportRequest) {
    createBill.mutate(request, {
      onError: (error) => {
        const warning = billCoverageWarning(error)
        if (warning) setPartial({ warning, request })
      },
    })
  }

  function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!validation.request || disabled) return
    submitRequest(validation.request)
  }

  return (
    <form className='grid gap-4' onSubmit={submit}>
      <BillCoverageDialog
        warning={partial?.warning ?? null}
        onClose={() => setPartial(null)}
        onConfirm={(confirm_retained_from) => {
          if (!partial) return
          setPartial(null)
          submitRequest({ ...partial.request, confirm_retained_from })
        }}
      />
      {!list.enabled && (
        <Alert>
          <AlertTitle>{t('New bills are unavailable')}</AlertTitle>
          <AlertDescription>
            {list.unavailable_reason && <p>{list.unavailable_reason}</p>}
            <p>{t('Existing bills and published files remain available.')}</p>
          </AlertDescription>
        </Alert>
      )}

      <div className='grid gap-4 sm:grid-cols-2 xl:grid-cols-5'>
        <div className='grid gap-1.5'>
          <Label htmlFor='bill-start-date'>{t('Start date')}</Label>
          <Input
            id='bill-start-date'
            type='date'
            required
            value={values.startDate}
            disabled={disabled}
            onChange={(event) => update('startDate', event.target.value)}
          />
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor='bill-end-date'>{t('End date')}</Label>
          <Input
            id='bill-end-date'
            type='date'
            required
            value={values.endDate}
            disabled={disabled}
            onChange={(event) => update('endDate', event.target.value)}
          />
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor='bill-user-id'>{t('User ID')}</Label>
          <Input
            id='bill-user-id'
            inputMode='numeric'
            value={values.userId}
            disabled={disabled}
            placeholder={t('Optional')}
            onChange={(event) => update('userId', event.target.value)}
          />
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor='bill-token-id'>{t('Token ID')}</Label>
          <Input
            id='bill-token-id'
            inputMode='numeric'
            value={values.tokenId}
            disabled={disabled}
            placeholder={t('Optional')}
            onChange={(event) => update('tokenId', event.target.value)}
          />
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor='bill-group'>{t('Group')}</Label>
          <Input
            id='bill-group'
            value={values.group}
            disabled={disabled}
            placeholder={t('Optional')}
            onChange={(event) => update('group', event.target.value)}
          />
        </div>
      </div>

      <div className='flex flex-wrap items-center justify-between gap-3'>
        <p className='text-muted-foreground text-xs'>
          {t('Dates use Beijing time and include both calendar days.')}
          {validation.request &&
            ` ${t('{{count}} calendar days', { count: countInclusiveDays(values.startDate, values.endDate) })}`}
          {currentMonth ? ` ${t('This period includes the current Beijing month; it is not final.')}` : ''}
          {list.source ? ` ${t('Source')}: ${list.source}` : ''}
        </p>
        <Button type='submit' disabled={disabled || Boolean(validation.error)}>
          {createBill.isPending ? t('Creating...') : t('Create bill')}
        </Button>
      </div>
      {validation.error && (
        <p className='text-destructive text-xs' role='alert'>
          {t(validation.error)}
        </p>
      )}
    </form>
  )
}
