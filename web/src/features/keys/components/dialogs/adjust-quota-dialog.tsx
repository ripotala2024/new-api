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
import { useMutation } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Textarea } from '@/components/ui/textarea'
import {
  displayAmountToQuota,
  formatQuotaWithCurrency,
  getCurrencyLabel,
} from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'

import { adjustApiKeyQuota } from '../../api'
import type { AdjustApiKeyQuotaMode, ApiKey } from '../../types'

type AdjustQuotaDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  apiKey: ApiKey | null
  useAdminEndpoint: boolean
  onAdjusted: () => void
}

export function AdjustQuotaDialog(props: AdjustQuotaDialogProps) {
  const { t } = useTranslation()
  const [mode, setMode] = useState<AdjustApiKeyQuotaMode>('add')
  const [amount, setAmount] = useState('')
  const [remark, setRemark] = useState('')

  useEffect(() => {
    if (props.open) {
      setMode('add')
      setAmount('')
      setRemark('')
    }
  }, [props.open])

  const apiKey = props.apiKey
  const quotaDelta = displayAmountToQuota(amount)
  const remaining = apiKey?.remain_quota ?? 0

  // 扣减不能超过当前余额。后端同样会拒（`AdjustTokenQuota` 的
  // `WHERE remain_quota >= ?` 让 RowsAffected 为 0），但那是一次白跑的请求
  // 加一个「余额不足」toast；在本地拦住能直接讲清超了多少。
  const exceedsRemaining =
    mode === 'subtract' && quotaDelta !== null && quotaDelta > remaining

  const canSubmit = quotaDelta !== null && quotaDelta > 0 && !exceedsRemaining

  const mutation = useMutation({
    mutationFn: async () => {
      if (!apiKey || quotaDelta === null) {
        throw new Error('invalid state')
      }
      const res = await adjustApiKeyQuota(
        apiKey.id,
        { mode, value: quotaDelta, remark: remark.trim() || undefined },
        props.useAdminEndpoint
      )
      if (!res.success) {
        throw new Error(res.message || t('Failed to adjust balance'))
      }
      return res.data
    },
    onSuccess: (data) => {
      // 后端回传调整前后两个值，直接展示迁移轨迹而不是只报终值：
      // 并发扣费可能让结果与操作者的心算不符，显示 before 能让这种情况自解释。
      if (data) {
        toast.success(
          t('Balance adjusted from {{before}} to {{after}}', {
            before: formatQuotaWithCurrency(data.before),
            after: formatQuotaWithCurrency(data.remain_quota),
          })
        )
      } else {
        toast.success(t('Balance adjusted'))
      }
      // 列表走 provider 的 refreshTrigger（它是 queryKey 的一部分），
      // 不是 invalidateQueries —— 后者对这个 key 组合不生效。
      props.onAdjusted()
      props.onOpenChange(false)
    },
    onError: (error: Error) => {
      handleServerError(error, t('Failed to adjust balance'))
    },
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Adjust API key balance')}
      description={t(
        'Balance changes are applied as an increment, so a concurrent deduction cannot be overwritten.'
      )}
      footer={
        <>
          <Button
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={mutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            onClick={() => mutation.mutate()}
            disabled={!canSubmit || mutation.isPending}
          >
            {t('Confirm')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        <dl className='bg-muted/50 grid grid-cols-2 gap-2 rounded-md p-3 text-sm'>
          <dt className='text-muted-foreground'>{t('API key')}</dt>
          <dd data-slot='adjust-quota-key-name'>{apiKey?.name ?? '-'}</dd>
          <dt className='text-muted-foreground'>{t('Current balance')}</dt>
          <dd data-slot='adjust-quota-remaining'>
            {formatQuotaWithCurrency(remaining)}
          </dd>
        </dl>

        <div className='space-y-2'>
          <Label>{t('Direction')}</Label>
          <RadioGroup
            value={mode}
            onValueChange={(value) => setMode(value as AdjustApiKeyQuotaMode)}
            className='flex gap-6'
          >
            <Label className='flex items-center gap-2 font-normal'>
              <RadioGroupItem value='add' />
              {t('Add')}
            </Label>
            <Label className='flex items-center gap-2 font-normal'>
              <RadioGroupItem value='subtract' />
              {t('Deduct')}
            </Label>
          </RadioGroup>
        </div>

        <div className='space-y-2'>
          <Label htmlFor='adjust-quota-amount'>
            {t('Amount ({{unit}})', { unit: getCurrencyLabel() })}
          </Label>
          <Input
            id='adjust-quota-amount'
            type='number'
            min={0}
            step='any'
            value={amount}
            onChange={(event) => setAmount(event.target.value)}
          />
          {exceedsRemaining ? (
            <p className='text-destructive text-xs'>
              {t('Cannot deduct more than the current balance.')}
            </p>
          ) : null}
        </div>

        <div className='space-y-2'>
          <Label htmlFor='adjust-quota-remark'>{t('Remark')}</Label>
          <Textarea
            id='adjust-quota-remark'
            rows={2}
            value={remark}
            onChange={(event) => setRemark(event.target.value)}
            placeholder={t('Shown in the audit log for this adjustment')}
          />
        </div>
      </div>
    </Dialog>
  )
}
