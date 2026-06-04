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
import { api } from '@/lib/api'
import type {
  DegradationRule,
  DegradationRuleDeleteResponse,
  DegradationRuleListResponse,
  DegradationRuleResponse,
} from './types'

// ============================================================================
// Degradation Rule APIs
// ============================================================================

/**
 * Get all degradation rules
 */
export async function getDegradationRules(): Promise<DegradationRuleListResponse> {
  const res = await api.get('/api/degradation-rules')
  return res.data
}

/**
 * Get a single degradation rule by ID
 */
export async function getDegradationRule(id: number): Promise<DegradationRuleResponse> {
  const res = await api.get(`/api/degradation-rules/${id}`)
  return res.data
}

/**
 * Create a new degradation rule
 */
export async function createDegradationRule(
  rule: Omit<DegradationRule, 'id' | 'created_at' | 'updated_at'>
): Promise<DegradationRuleResponse> {
  const res = await api.post('/api/degradation-rules', rule)
  return res.data
}

/**
 * Update an existing degradation rule
 */
export async function updateDegradationRule(
  id: number,
  rule: Omit<DegradationRule, 'created_at' | 'updated_at'>
): Promise<DegradationRuleResponse> {
  const res = await api.put(`/api/degradation-rules/${id}`, rule)
  return res.data
}

/**
 * Delete a degradation rule
 */
export async function deleteDegradationRule(id: number): Promise<DegradationRuleDeleteResponse> {
  const res = await api.delete(`/api/degradation-rules/${id}`)
  return res.data
}
