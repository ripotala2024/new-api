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

// ============================================================================
// Degradation Rule Types
// ============================================================================

export interface DegradationRule {
  id?: number
  name: string
  type: 'consecutive_fail' | 'window_fail_count'
  fail_count?: number
  window_sec?: number
  window_count?: number
  action: 'disable' | 'alert' | 'noop'
  enabled: boolean
  config_json?: string
  created_at?: string
  updated_at?: string
}

// ============================================================================
// API Response Types
// ============================================================================

export interface DegradationRuleListResponse {
  success: boolean
  message?: string
  data: DegradationRule[]
}

export interface DegradationRuleResponse {
  success: boolean
  message?: string
  data: DegradationRule
}

export interface DegradationRuleDeleteResponse {
  success: boolean
  message?: string
}
