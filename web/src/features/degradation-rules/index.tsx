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
import { RuleList } from './components/rule-list'
import { EditRuleModal } from './components/edit-rule-modal'
import { createDegradationRule, deleteDegradationRule, updateDegradationRule } from './api'
import type { DegradationRule } from './types'

export function DegradationRules() {
  const { t } = useTranslation()
  const [editingRule, setEditingRule] = useState<DegradationRule | null>(null)
  const [showEditModal, setShowEditModal] = useState(false)
  const [refreshKey, setRefreshKey] = useState(0)

  const handleCreate = () => {
    setEditingRule(null)
    setShowEditModal(true)
  }

  const handleEdit = (rule: DegradationRule) => {
    setEditingRule(rule)
    setShowEditModal(true)
  }

  const handleSave = async (rule: Omit<DegradationRule, 'id' | 'created_at' | 'updated_at'>) => {
    if (editingRule?.id) {
      await updateDegradationRule(editingRule.id, { ...rule, id: editingRule.id })
    } else {
      await createDegradationRule(rule)
    }
    setRefreshKey((prev) => prev + 1)
    setShowEditModal(false)
  }

  const handleDelete = async (id: number) => {
    if (window.confirm(t('Are you sure to delete this rule?'))) {
      await deleteDegradationRule(id)
      setRefreshKey((prev) => prev + 1)
    }
  }

  return (
    <div className="p-6">
      <div className="flex justify-between items-center mb-4">
        <div>
          <h1 className="text-2xl font-bold">{t('Degradation Rules')}</h1>
          <p className="text-gray-600 text-sm mt-1">
            {t('Manage automatic degradation rules for channel failures')}
          </p>
        </div>
        <button
          onClick={handleCreate}
          className="px-4 py-2 bg-blue-500 text-white rounded hover:bg-blue-600"
        >
          {t('Create New Rule')}
        </button>
      </div>

      <RuleList onEdit={handleEdit} onDelete={handleDelete} refreshTrigger={refreshKey} />

      <EditRuleModal
        open={showEditModal}
        rule={editingRule}
        onClose={() => setShowEditModal(false)}
        onSave={handleSave}
      />
    </div>
  )
}

export default DegradationRules
