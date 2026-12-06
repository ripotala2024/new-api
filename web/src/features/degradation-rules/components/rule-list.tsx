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
import { getDegradationRules } from '../api'
import type { DegradationRule } from '../types'

interface RuleListProps {
  onEdit: (rule: DegradationRule) => void
  onDelete: (id: number) => void
  refreshTrigger?: number
}

export function RuleList({ onEdit, onDelete, refreshTrigger }: RuleListProps) {
  const { t } = useTranslation()
  const [rules, setRules] = useState<DegradationRule[]>([])
  const [loading, setLoading] = useState(false)

  const loadRules = async () => {
    setLoading(true)
    try {
      const res = await getDegradationRules()
      if (res.success) {
        setRules(res.data)
      }
    } catch (err) {
      console.error('加载规则失败:', err)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    loadRules()
  }, [refreshTrigger])

  const getTypeLabel = (type: string) => {
    return type === 'consecutive_fail' ? t('Consecutive Failures') : t('Window Failure Count')
  }

  const getThresholdLabel = (rule: DegradationRule) => {
    if (rule.type === 'consecutive_fail') {
      return t('{{count}} consecutive times', { count: rule.fail_count })
    }
    return t('{{count}} times in {{seconds}}s', {
      count: rule.window_count,
      seconds: rule.window_sec,
    })
  }

  const getActionLabel = (action: string) => {
    const actionMap: Record<string, string> = {
      disable: t('Disable'),
      alert: t('Alert'),
      noop: t('No Action'),
    }
    return actionMap[action] || action
  }

  if (loading) {
    return <div className="p-4 text-center">{t('Loading...')}</div>
  }

  return (
    <div className="overflow-x-auto">
      <table className="w-full border-collapse">
        <thead>
          <tr className="border-b">
            <th className="px-4 py-2 text-left">ID</th>
            <th className="px-4 py-2 text-left">{t('Rule Name')}</th>
            <th className="px-4 py-2 text-left">{t('Type')}</th>
            <th className="px-4 py-2 text-left">{t('Threshold')}</th>
            <th className="px-4 py-2 text-left">{t('Action')}</th>
            <th className="px-4 py-2 text-left">{t('Status')}</th>
            <th className="px-4 py-2 text-left">{t('Operations')}</th>
          </tr>
        </thead>
        <tbody>
          {rules.map((rule) => (
            <tr key={rule.id} className="border-b hover:bg-gray-50">
              <td className="px-4 py-2">{rule.id}</td>
              <td className="px-4 py-2">{rule.name}</td>
              <td className="px-4 py-2">{getTypeLabel(rule.type)}</td>
              <td className="px-4 py-2">{getThresholdLabel(rule)}</td>
              <td className="px-4 py-2">{getActionLabel(rule.action)}</td>
              <td className="px-4 py-2">
                <span
                  className={rule.enabled ? 'text-green-600 font-medium' : 'text-gray-400'}
                >
                  {rule.enabled ? t('Enabled') : t('Disabled')}
                </span>
              </td>
              <td className="px-4 py-2">
                <div className="flex gap-2">
                  <button
                    onClick={() => onEdit(rule)}
                    className="px-3 py-1 text-sm bg-blue-500 text-white rounded hover:bg-blue-600"
                  >
                    {t('Edit')}
                  </button>
                  <button
                    onClick={() => rule.id && onDelete(rule.id)}
                    className="px-3 py-1 text-sm bg-red-500 text-white rounded hover:bg-red-600"
                  >
                    {t('Delete')}
                  </button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {rules.length === 0 && !loading && (
        <div className="p-8 text-center text-gray-500">{t('No degradation rules found')}</div>
      )}
    </div>
  )
}
