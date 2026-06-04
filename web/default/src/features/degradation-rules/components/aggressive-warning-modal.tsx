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

interface AggressiveWarningModalProps {
  open: boolean
  onConfirm: () => void
  onCancel: () => void
  ruleType: string
}

export function AggressiveWarningModal({
  open,
  onConfirm,
  onCancel,
  ruleType,
}: AggressiveWarningModalProps) {
  const { t } = useTranslation()
  const [confirmText, setConfirmText] = useState('')
  const isValid = confirmText === t('I confirm') || confirmText === '我确认'

  if (!open) return null

  const ruleTypeLabel =
    ruleType === 'consecutive_fail'
      ? t('1 consecutive failure triggers')
      : t('1 failure in window triggers')

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center">
      <div className="fixed inset-0 bg-black/50" onClick={onCancel} />
      <div className="relative bg-white rounded-lg p-6 w-[480px] shadow-xl">
        <h2 className="text-xl font-semibold mb-4 text-red-600">
          {t('Aggressive Rule Confirmation')}
        </h2>

        <div className="text-gray-700 mb-4">
          <p className="mb-3">
            {t(
              'You are creating a "{{ruleType}}" rule. This configuration has high risks:',
              { ruleType: ruleTypeLabel }
            )}
          </p>
          <ul className="list-disc pl-6 space-y-2 text-sm">
            <li>{t('Normal transient network jitter will be misjudged as failures')}</li>
            <li>{t('May cause a large number of channels to be incorrectly disabled')}</li>
            <li>{t('Recommended threshold ≥ 3 to filter transient fluctuations')}</li>
          </ul>
        </div>

        <div className="mb-4">
          <label className="block mb-2 text-sm font-medium">
            {t('Please enter "{{text}}" to continue', { text: t('I confirm') })}
          </label>
          <input
            type="text"
            value={confirmText}
            onChange={(e) => setConfirmText(e.target.value)}
            className="w-full px-3 py-2 border border-gray-300 rounded focus:outline-none focus:ring-2 focus:ring-red-500"
            placeholder={t('I confirm')}
          />
        </div>

        <div className="flex justify-end gap-3">
          <button
            onClick={onCancel}
            className="px-4 py-2 bg-gray-200 text-gray-700 rounded hover:bg-gray-300"
          >
            {t('Cancel')}
          </button>
          <button
            onClick={onConfirm}
            disabled={!isValid}
            className={`px-4 py-2 rounded ${
              isValid
                ? 'bg-red-600 text-white hover:bg-red-700'
                : 'bg-gray-300 text-gray-500 cursor-not-allowed'
            }`}
          >
            {t('Confirm Create')}
          </button>
        </div>
      </div>
    </div>
  )
}
