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

  // 表单 UI 待 Task 19 实现
  if (!open) return null

  return (
    <>
      <div className="fixed inset-0 z-50 flex items-center justify-center">
        <div className="fixed inset-0 bg-black/50" onClick={onClose} />
        <div className="relative bg-white rounded-lg p-6 w-[560px] shadow-xl">
          <h2 className="text-xl font-semibold mb-4">
            {rule ? '编辑规则' : '新建规则'}
          </h2>
          <p className="text-gray-500">表单 UI 将在 Task 19 实现</p>
          <div className="flex justify-end gap-3 mt-6">
            <button
              onClick={onClose}
              className="px-4 py-2 bg-gray-200 text-gray-700 rounded hover:bg-gray-300"
            >
              取消
            </button>
            <button
              onClick={handleSubmit}
              disabled={saving}
              className="px-4 py-2 bg-blue-500 text-white rounded hover:bg-blue-600 disabled:bg-gray-300 disabled:cursor-not-allowed"
            >
              {saving ? '保存中...' : '保存'}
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
