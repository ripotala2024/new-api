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

import { StatusBadge } from '@/components/status-badge'

import {
  diagnoseLabelKey,
  diagnoseSeverity,
  type DiagnoseSeverity,
} from '../lib/diagnose'
import type { DiagnoseWarning } from '../types'

const SEVERITY_VARIANT: Record<DiagnoseSeverity, 'danger' | 'warning' | 'info'> =
  {
    critical: 'danger',
    warning: 'warning',
    info: 'info',
  }

/**
 * Renders diagnose warnings for one dept or key.
 *
 * Takes the structured `{type, models}` shape. The `diagnose-all` endpoint
 * returns flat strings instead, so callers must map those through
 * `parseDiagnoseIssue()` first.
 */
export function DiagnoseWarningList({
  warnings,
}: {
  warnings: DiagnoseWarning[]
}) {
  const { t } = useTranslation()

  if (warnings.length === 0) return null

  return (
    <ul className='space-y-1.5'>
      {warnings.map((warning) => {
        const severity = diagnoseSeverity(warning.type)
        const models = warning.models ?? []
        return (
          <li
            // Type plus models is unique per list: the backend emits each
            // warning type at most once per dept or key.
            key={`${warning.type}:${models.join(',')}`}
            className='flex flex-wrap items-center gap-2 text-sm'
          >
            <StatusBadge
              variant={SEVERITY_VARIANT[severity]}
              label={t(diagnoseLabelKey(warning.type))}
            />
            {models.length > 0 && (
              <span className='text-muted-foreground font-mono text-xs break-all'>
                {models.join(', ')}
              </span>
            )}
          </li>
        )
      })}
    </ul>
  )
}
