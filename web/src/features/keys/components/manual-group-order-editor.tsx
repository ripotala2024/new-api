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
import { Reorder } from 'motion/react'
import { useMemo, type ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'

import { AutoGroupOrderItem } from '@/components/auto-group-order-item'
import { Badge } from '@/components/ui/badge'
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from '@/components/ui/empty'
import { cn } from '@/lib/utils'

import {
  ApiKeyGroupCombobox,
  type ApiKeyGroupOption,
} from './api-key-group-combobox'
import { GroupRatioBadge } from './auto-group-visuals'

/**
 * Ordered editor for manual multi-group routing (`model.Token.Groups`).
 *
 * Kept separate from `AutoGroupOrderEditor` on purpose. That component is
 * upstream-owned and models a different feature: global-Auto inheritance with
 * an inherit/custom mode. Manual routing has no inheritance, derives its first
 * entry from the selected group, and is mutually exclusive with Auto. Folding
 * both into one component would mean branching on mode throughout, and would
 * put our changes in a file upstream actively edits.
 *
 * The row renderer (`AutoGroupOrderItem`) is shared — it carries no Auto
 * semantics, only drag/move/remove affordances.
 */
type ManualGroupOrderEditorProps = Omit<ComponentProps<'div'>, 'onChange'> & {
  /**
   * Ordered routing candidates. `value[0]` must equal `primaryGroup` — the
   * backend's `NormalizeGroups()` enforces that invariant by rewriting
   * `group` from `groups[0]`.
   */
  value: string[]
  /** The key's main group; it anchors the first position. */
  primaryGroup: string
  options: ApiKeyGroupOption[]
  /**
   * Receives the new order. When the first entry changes the caller must also
   * update the key's `group` field, otherwise the backend rewrites it anyway
   * and the operator's selected group changes without them touching it.
   */
  onChange: (groups: string[]) => void
  'data-slot'?: string
  'data-form-root'?: string
}

export function ManualGroupOrderEditor(props: ManualGroupOrderEditorProps) {
  const { t } = useTranslation()

  const candidates = useMemo(
    () =>
      props.options.filter(
        (option) =>
          option.value !== 'auto' && !props.value.includes(option.value)
      ),
    [props.options, props.value]
  )

  const ratioOf = (group: string) =>
    props.options.find((option) => option.value === group)?.ratio

  const handleAdd = (group: string) => {
    if (props.value.includes(group)) return
    // Seed the primary group into first position when the list is still empty,
    // so the groups[0] === group invariant holds without the operator having
    // to know about it.
    const base =
      props.value.length === 0 && props.primaryGroup
        ? [props.primaryGroup]
        : props.value
    if (group === props.primaryGroup) {
      props.onChange(base)
      return
    }
    props.onChange([...base, group])
  }

  const handleRemove = (group: string) => {
    const next = props.value.filter((item) => item !== group)
    // Dropping to a single entry means "no multi-group routing", which the
    // payload encodes as an empty list rather than a one-element one.
    props.onChange(next.length <= 1 ? [] : next)
  }

  const handleMove = (index: number, direction: 'up' | 'down') => {
    const targetIndex = direction === 'up' ? index - 1 : index + 1
    if (targetIndex < 0 || targetIndex >= props.value.length) return
    const next = [...props.value]
    ;[next[index], next[targetIndex]] = [next[targetIndex], next[index]]
    props.onChange(next)
  }

  return (
    <div
      id={props.id}
      data-slot={props['data-slot']}
      data-form-root={props['data-form-root']}
      role='group'
      tabIndex={-1}
      aria-label={props['aria-label'] || t('Routing group order')}
      aria-describedby={props['aria-describedby']}
      aria-invalid={props['aria-invalid']}
      className={cn('flex flex-col gap-3', props.className)}
    >
      <p className='text-muted-foreground text-xs' aria-live='polite'>
        {props.value.length > 1
          ? t('{{count}} routing groups, tried in order', {
              count: props.value.length,
            })
          : t('Single group routing. Add another group to enable fallback.')}
      </p>

      <ApiKeyGroupCombobox
        options={candidates}
        value={undefined}
        onValueChange={handleAdd}
        placeholder={t('Add routing group')}
        disabled={candidates.length === 0}
      />

      {props.value.length === 0 && (
        <Empty className='min-h-24 border'>
          <EmptyHeader>
            <EmptyTitle>{t('Routing group order')}</EmptyTitle>
            <EmptyDescription>
              {t(
                'Requests use the selected group only. Add a second group to allow fallback.'
              )}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      )}

      {props.value.length > 0 && (
        <Reorder.Group
          axis='y'
          values={props.value}
          onReorder={props.onChange}
          className='flex flex-col gap-2'
        >
          {props.value.map((group, index) => (
            <AutoGroupOrderItem
              key={group}
              group={group}
              index={index}
              count={props.value.length}
              onMove={handleMove}
              onRemove={handleRemove}
            >
              {index === 0 && (
                <Badge variant='secondary' data-slot='manual-group-primary'>
                  {t('Primary')}
                </Badge>
              )}
              <GroupRatioBadge ratio={ratioOf(group)} />
            </AutoGroupOrderItem>
          ))}
        </Reorder.Group>
      )}
    </div>
  )
}
