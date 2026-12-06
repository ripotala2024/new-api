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
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { DegradationRule } from '../types'
import { AggressiveWarningModal } from './aggressive-warning-modal'

interface EditRuleModalProps {
  open: boolean
  rule?: DegradationRule | null
  onClose: () => void
  onSave: (rule: Omit<DegradationRule, 'id' | 'created_at' | 'updated_at'>) => Promise<void>
}

export function EditRuleModal({ open, rule, onClose, onSave }: EditRuleModalProps) {
  const [formData, setFormData] = useState<Partial<DegradationRule>>({
    name: '',
    type: 'consecutive_fail',
    fail_count: 5,
    window_sec: 300,
    window_count: 10,
    action: 'disable',
    enabled: true,
  })
  const [showWarning, setShowWarning] = useState(false)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    if (rule) {
      setFormData(rule)
    } else {
      setFormData({
        name: '',
        type: 'consecutive_fail',
        fail_count: 5,
        window_sec: 300,
        window_count: 10,
        action: 'disable',
        enabled: true,
      })
    }
  }, [rule, open])

  const isAggressive = () => {
    if (formData.type === 'consecutive_fail' && formData.fail_count && formData.fail_count <= 2) {
      return true
    }
    if (formData.type === 'window_fail_count' && formData.window_count && formData.window_count <= 2) {
      return true
    }
    return false
  }

  const handleSubmit = async () => {
    if (isAggressive()) {
      setShowWarning(true)
      return
    }
    await doSave()
  }

  const handleConfirmAggressive = async () => {
    setShowWarning(false)
    await doSave()
  }

  const doSave = async () => {
    setSaving(true)
    try {
      await onSave(formData as Omit<DegradationRule, 'id' | 'created_at' | 'updated_at'>)
      onClose()
    } catch (err) {
      console.error('保存失败:', err)
    } finally {
      setSaving(false)
    }
  }

  const { t } = useTranslation()

  if (!open) return null

  return (
    <>
      <div className="fixed inset-0 z-50 flex items-center justify-center">
        <div className="fixed inset-0 bg-black/50" onClick={onClose} />
        <div className="relative bg-white rounded-lg p-6 w-[560px] shadow-xl max-h-[90vh] overflow-y-auto">
          <h2 className="text-xl font-semibold mb-4">
            {rule ? t('Edit Rule') : t('Create New Rule')}
          </h2>

          <div className="space-y-4">
            <div>
              <label className="block mb-2 text-sm font-medium">{t('Rule Name')}</label>
              <input
                type="text"
                value={formData.name}
                onChange={(e) => setFormData({ ...formData, name: e.target.value })}
                className="w-full px-3 py-2 border border-gray-300 rounded focus:outline-none focus:ring-2 focus:ring-blue-500"
                placeholder={t('Enter rule name')}
              />
            </div>

            <div>
              <label className="block mb-2 text-sm font-medium">{t('Rule Type')}</label>
              <select
                value={formData.type}
                onChange={(e) =>
                  setFormData({
                    ...formData,
                    type: e.target.value as 'consecutive_fail' | 'window_fail_count',
                  })
                }
                className="w-full px-3 py-2 border border-gray-300 rounded focus:outline-none focus:ring-2 focus:ring-blue-500"
              >
                <option value="consecutive_fail">{t('Consecutive Failures')}</option>
                <option value="window_fail_count">{t('Window Failure Count')}</option>
              </select>
            </div>

            {formData.type === 'consecutive_fail' && (
              <div>
                <label className="block mb-2 text-sm font-medium">
                  {t('Consecutive Failure Count')}
                </label>
                <input
                  type="number"
                  min="1"
                  value={formData.fail_count || 5}
                  onChange={(e) =>
                    setFormData({ ...formData, fail_count: parseInt(e.target.value) || 5 })
                  }
                  className="w-full px-3 py-2 border border-gray-300 rounded focus:outline-none focus:ring-2 focus:ring-blue-500"
                />
                <p className="text-xs text-gray-500 mt-1">
                  {t('Recommended: ≥ 3 to avoid false positives')}
                </p>
              </div>
            )}

            {formData.type === 'window_fail_count' && (
              <>
                <div>
                  <label className="block mb-2 text-sm font-medium">
                    {t('Time Window (seconds)')}
                  </label>
                  <input
                    type="number"
                    min="60"
                    value={formData.window_sec || 300}
                    onChange={(e) =>
                      setFormData({ ...formData, window_sec: parseInt(e.target.value) || 300 })
                    }
                    className="w-full px-3 py-2 border border-gray-300 rounded focus:outline-none focus:ring-2 focus:ring-blue-500"
                  />
                  <p className="text-xs text-gray-500 mt-1">{t('Minimum: 60 seconds')}</p>
                </div>
                <div>
                  <label className="block mb-2 text-sm font-medium">
                    {t('Failure Count in Window')}
                  </label>
                  <input
                    type="number"
                    min="1"
                    value={formData.window_count || 10}
                    onChange={(e) =>
                      setFormData({ ...formData, window_count: parseInt(e.target.value) || 10 })
                    }
                    className="w-full px-3 py-2 border border-gray-300 rounded focus:outline-none focus:ring-2 focus:ring-blue-500"
                  />
                  <p className="text-xs text-gray-500 mt-1">
                    {t('Recommended: ≥ 3 to avoid false positives')}
                  </p>
                </div>
              </>
            )}

            <div>
              <label className="block mb-2 text-sm font-medium">{t('Action on Trigger')}</label>
              <select
                value={formData.action}
                onChange={(e) =>
                  setFormData({
                    ...formData,
                    action: e.target.value as 'disable' | 'alert' | 'noop',
                  })
                }
                className="w-full px-3 py-2 border border-gray-300 rounded focus:outline-none focus:ring-2 focus:ring-blue-500"
              >
                <option value="disable">{t('Disable')}</option>
                <option value="alert">{t('Alert')}</option>
                <option value="noop">{t('No Action')}</option>
              </select>
            </div>

            <div>
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={formData.enabled}
                  onChange={(e) => setFormData({ ...formData, enabled: e.target.checked })}
                  className="w-4 h-4 text-blue-600 rounded focus:ring-blue-500"
                />
                <span className="text-sm font-medium">{t('Enable Rule')}</span>
              </label>
            </div>
          </div>

          <div className="flex justify-end gap-3 mt-6">
            <button
              onClick={onClose}
              className="px-4 py-2 bg-gray-200 text-gray-700 rounded hover:bg-gray-300"
            >
              {t('Cancel')}
            </button>
            <button
              onClick={handleSubmit}
              disabled={saving}
              className="px-4 py-2 bg-blue-500 text-white rounded hover:bg-blue-600 disabled:bg-gray-300 disabled:cursor-not-allowed"
            >
              {saving ? t('Saving...') : t('Save')}
            </button>
          </div>
        </div>
      </div>

      <AggressiveWarningModal
        open={showWarning}
        onConfirm={handleConfirmAggressive}
        onCancel={() => setShowWarning(false)}
        ruleType={formData.type || 'consecutive_fail'}
      />
    </>
  )
}
