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

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'

import { billCoverageWarning } from '../api'
import {
  useBillExport,
  useCancelBillExport,
  useDownloadBillFile,
  useRegenerateBillExport,
  useRetryBillExport,
} from '../hooks'
import {
  billProgressPercent,
  formatFileSize,
  formatUnixTime,
  isBillActive,
  isDownloadExpired,
  type Bill,
  type BillCoverageWarning,
  type BillFileKind,
  type BillPhase,
  type BillStatus,
} from '../model'
import { BillCoverageDialog } from './bill-coverage-dialog'

const STATUS_LABELS: Record<BillStatus, string> = {
  pending: 'Pending',
  running: 'Running',
  succeeded: 'Succeeded',
  failed: 'Failed',
  canceled: 'Canceled',
}

const PHASE_LABELS: Record<BillPhase, string> = {
  pending: 'Pending',
  checking: 'Checking',
  extracting: 'Extracting',
  generating: 'Generating',
  validating: 'Validating',
  packaging: 'Packaging',
  completed: 'Completed',
}

const FILE_KIND_LABELS: Record<BillFileKind, string> = {
  summary: 'Summary',
  detail: 'Detail',
  archive: 'Archive',
  manifest: 'Manifest',
  readme: 'Readme',
}

function statusVariant(status: BillStatus): 'default' | 'secondary' | 'destructive' | 'outline' {
  if (status === 'succeeded') return 'default'
  if (status === 'failed') return 'destructive'
  if (status === 'canceled') return 'outline'
  return 'secondary'
}

function FileList({ bill }: { bill: Bill }) {
  const { t } = useTranslation()
  const download = useDownloadBillFile()
  const now = Date.now()

  if (bill.files.length === 0) {
    return <p className='text-muted-foreground text-xs'>{t('No published files yet')}</p>
  }

  return (
    <ul className='grid gap-2'>
      {bill.files.map((file) => {
        const expired = bill.expired || isDownloadExpired(file.expires_at, now)
        return (
          <li
            key={file.id}
            className='flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2'
          >
            <div className='min-w-0'>
              <p className='truncate text-sm font-medium'>{file.name}</p>
              <p className='text-muted-foreground text-xs'>
                {t(FILE_KIND_LABELS[file.kind])}
                {file.date ? ` · ${file.date}` : ''}
                {file.part != null ? ` · ${t('Part')} ${file.part}` : ''}
                {file.rows != null ? ` · ${file.rows} ${t('rows')}` : ''}
                {` · ${formatFileSize(file.bytes)}`}
                {` · ${t('Expires')} ${formatUnixTime(file.expires_at)}`}
              </p>
            </div>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={expired || download.isPending}
              onClick={() => download.mutate({ billId: bill.id, fileId: file.id })}
            >
              {expired ? t('Expired') : t('Download')}
            </Button>
          </li>
        )
      })}
    </ul>
  )
}

function BillCard({ bill: listedBill, enabled }: { bill: Bill; enabled: boolean }) {
  const { t } = useTranslation()
  const detail = useBillExport(listedBill.id, isBillActive(listedBill))
  const bill = isBillActive(listedBill) ? (detail.data ?? listedBill) : listedBill
  const cancelBill = useCancelBillExport()
  const retryBill = useRetryBillExport()
  const regenerateBill = useRegenerateBillExport()
  const [regenerateOpen, setRegenerateOpen] = useState(false)
  const [partial, setPartial] = useState<{ warning: BillCoverageWarning; action: 'retry' | 'regenerate' } | null>(null)
  const progress = billProgressPercent(bill)
  const active = isBillActive(bill)
  const busy = cancelBill.isPending || retryBill.isPending || regenerateBill.isPending

  function restartBill(action: 'retry' | 'regenerate', confirmRetainedFrom?: number) {
    const mutation = action === 'retry' ? retryBill : regenerateBill
    mutation.mutate({ id: bill.id, confirmRetainedFrom }, {
      onSuccess: () => setRegenerateOpen(false),
      onError: (error) => {
        const warning = billCoverageWarning(error)
        if (warning) {
          setRegenerateOpen(false)
          setPartial({ warning, action })
        }
      },
    })
  }

  return (
    <article className='grid gap-3 rounded-xl border p-4'>
      <div className='flex flex-wrap items-start justify-between gap-3'>
        <div className='min-w-0'>
          <div className='flex flex-wrap items-center gap-2'>
            <h3 className='text-sm font-semibold'>
              {bill.start_date} – {bill.end_date}
            </h3>
            <Badge variant={statusVariant(bill.status)}>
              {t(STATUS_LABELS[bill.status])}
            </Badge>
            <Badge variant='outline'>{t(PHASE_LABELS[bill.phase])}</Badge>
            {bill.open_period && <Badge variant='outline'>{t('Open period')}</Badge>}
            {bill.cancel_requested && <Badge variant='outline'>{t('Cancel requested')}</Badge>}
          </div>
          <p className='text-muted-foreground mt-1 text-xs'>
            {bill.user_id == null && bill.token_id == null && !bill.group
              ? t('All logs')
              : [
                  bill.user_id != null ? `${t('User ID')}: ${bill.user_id}` : '',
                  bill.token_id != null ? `${t('Token ID')}: ${bill.token_id}` : '',
                  bill.group ? `${t('Group')}: ${bill.group}` : '',
                ].filter(Boolean).join(' · ')}
            {` · ${t('Source')}: ${bill.source}`}
            {` · ${t('Version')}: ${bill.version}`}
            {` · ${t('Created by')}: ${bill.created_by}`}
            {` · ${t('Created')}: ${formatUnixTime(bill.created_at)}`}
            {bill.snapshot_at ? ` · ${t('Snapshot')}: ${formatUnixTime(bill.snapshot_at)}` : ''}
            {` · ${t('Beijing time')}`}
          </p>
          <p className='text-muted-foreground mt-1 text-xs break-all'>
            {t('Task ID')}: {bill.id}
          </p>
        </div>
        <div className='flex flex-wrap gap-2'>
          {active && (
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={busy || bill.cancel_requested}
              onClick={() => cancelBill.mutate(bill.id)}
            >
              {t('Cancel')}
            </Button>
          )}
          {bill.status === 'failed' && (
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={busy || !enabled}
              onClick={() => restartBill('retry')}
            >
              {t('Retry')}
            </Button>
          )}
          {bill.status === 'succeeded' && (
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={busy || !enabled}
              onClick={() => setRegenerateOpen(true)}
            >
              {t('Regenerate')}
            </Button>
          )}
        </div>
      </div>

      <div className='grid gap-1'>
        <div className='text-muted-foreground flex justify-between text-xs tabular-nums'>
          <span>
            {bill.current_date
              ? `${t('Current date')}: ${bill.current_date}`
              : t(PHASE_LABELS[bill.phase])}
          </span>
          <span>
            {bill.days_completed}/{bill.total_days} {t('days')} · {bill.rows_processed}{' '}
            {t('rows')}
          </span>
        </div>
        <Progress value={progress} aria-label={t('Bill progress')} />
      </div>

      {bill.error && (
        <p className='text-destructive text-xs' role='alert'>
          {bill.error}
        </p>
      )}
      {Boolean(bill.incomplete_before) && (
        <p className='text-muted-foreground text-xs' role='status'>
          {t('Data may be incomplete. Records before {{time}} may be missing; this bill contains only retained records.', { time: formatUnixTime(bill.incomplete_before) })}
        </p>
      )}
      <FileList bill={bill} />

      <BillCoverageDialog
        warning={partial?.warning ?? null}
        onClose={() => setPartial(null)}
        onConfirm={(retainedFrom) => {
          if (!partial) return
          setPartial(null)
          restartBill(partial.action, retainedFrom)
        }}
      />

      <ConfirmDialog
        open={regenerateOpen}
        onOpenChange={setRegenerateOpen}
        title={t('Regenerate bill')}
        desc={t('This creates a new bill version and keeps the published files.')}
        confirmText={t('Regenerate')}
        isLoading={regenerateBill.isPending}
        handleConfirm={() => restartBill('regenerate')}
      />
    </article>
  )
}

export function BillExportHistory({
  bills,
  loading,
  enabled,
}: {
  bills: Bill[]
  loading: boolean
  enabled: boolean
}) {
  const { t } = useTranslation()

  if (loading) {
    return (
      <div className='grid gap-3' aria-busy='true'>
        <Skeleton className='h-36 w-full' />
        <Skeleton className='h-36 w-full' />
      </div>
    )
  }

  if (bills.length === 0) {
    return (
      <div className='text-muted-foreground rounded-xl border border-dashed p-8 text-center text-sm'>
        {t('No bills yet')}
      </div>
    )
  }

  return (
    <div className='grid gap-3'>
      {bills.map((bill) => (
        <BillCard key={bill.id} bill={bill} enabled={enabled} />
      ))}
    </div>
  )
}
