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
import { useTranslation } from 'react-i18next'

import { Progress } from '@/components/ui/progress'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { cn } from '@/lib/utils'

type TokenDeptUsageCellProps = {
  usedQuota: number
  quotaLimit: number
}

/**
 * Bar turns amber past 70% and red past 90%, so pressure is visible at a glance.
 *
 * `Progress` composes its own indicator internally, so the colour is applied by
 * targeting the indicator's `data-slot` rather than a prop.
 */
function usageToneClass(pct: number): string {
  if (pct >= 90) return '[&_[data-slot=progress-indicator]]:bg-destructive'
  if (pct >= 70) return '[&_[data-slot=progress-indicator]]:bg-amber-500'
  return ''
}

/**
 * Usage ratio for one dept. `quotaLimit === 0` is the backend's "unlimited"
 * sentinel, so there is no ratio to show — render the used amount instead of a
 * misleading full or empty bar.
 */
export function TokenDeptUsageCell({
  usedQuota,
  quotaLimit,
}: TokenDeptUsageCellProps) {
  const { t } = useTranslation()
  const used = Number(usedQuota) || 0

  if (!quotaLimit) {
    return (
      <span className='text-muted-foreground text-xs'>
        {formatQuotaWithCurrency(used)} / {t('Unlimited')}
      </span>
    )
  }

  const pct = Math.min((used / quotaLimit) * 100, 100)

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <button type='button' className='flex w-28 items-center gap-2' />
        }
      >
        <Progress
          value={pct}
          aria-label={t('Quota usage')}
          className={cn('flex-1', usageToneClass(pct))}
        />
        <span className='text-muted-foreground w-9 shrink-0 text-right text-xs tabular-nums'>
          {pct.toFixed(0)}%
        </span>
      </TooltipTrigger>
      <TooltipContent className='space-y-0.5 text-xs'>
        <div>
          {t('Used Quota')}: {formatQuotaWithCurrency(used)}
        </div>
        <div>
          {t('Quota Limit')}: {formatQuotaWithCurrency(quotaLimit)}
        </div>
      </TooltipContent>
    </Tooltip>
  )
}
