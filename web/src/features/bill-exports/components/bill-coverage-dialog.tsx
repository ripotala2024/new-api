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

import { ConfirmDialog } from '@/components/confirm-dialog'

import { formatUnixTime, type BillCoverageWarning } from '../model'

export function BillCoverageDialog({
  warning,
  onClose,
  onConfirm,
}: {
  warning: BillCoverageWarning | null
  onClose: () => void
  onConfirm: (retainedFrom: number) => void
}) {
  const { t } = useTranslation()
  if (!warning) return null

  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      title={t('Bill data may be incomplete')}
      desc={t(
        'Records before {{time}} in this period may have been cleaned up. The selected dates stay unchanged and only remaining records will be exported.',
        { time: formatUnixTime(warning.incomplete_before) }
      )}
      confirmText={t('Export remaining records')}
      handleConfirm={() => onConfirm(warning.retained_from)}
    />
  )
}
