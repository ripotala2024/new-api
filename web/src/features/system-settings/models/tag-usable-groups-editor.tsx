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
import {
  AlertTriangle,
  ChevronDown,
  ChevronUp,
  PencilLine,
  Plus,
  Trash2,
} from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'

import { RenameTagDialog } from './rename-tag-dialog'

const sectionCardClassName = 'min-w-0 shadow-none'
const sectionHeaderClassName = 'gap-2 border-b'

/** The reserved tag that backs users without one (service/group.go:16-18). */
const DEFAULT_TAG = 'default'

type Rule = {
  _id: string
  tag: string
  groupName: string
  description: string
}

let _idCounter = 0
function uid() {
  return `tug_${++_idCounter}`
}

function safeParseJson(value: string): Record<string, unknown> {
  if (!value || !value.trim()) return {}
  try {
    const parsed = JSON.parse(value)
    return typeof parsed === 'object' && parsed !== null
      ? (parsed as Record<string, unknown>)
      : {}
  } catch {
    return {}
  }
}

/** TagUsableGroups is map[tag]map[group]description (setting/tag_usable_groups.go:9). */
function flattenRules(nested: Record<string, unknown>): Rule[] {
  const rules: Rule[] = []
  for (const [tag, inner] of Object.entries(nested)) {
    if (typeof inner !== 'object' || inner === null) continue
    for (const [groupName, desc] of Object.entries(
      inner as Record<string, unknown>
    )) {
      rules.push({
        _id: uid(),
        tag,
        groupName,
        description: typeof desc === 'string' ? desc : '',
      })
    }
  }
  return rules
}

function serializeRules(rules: Rule[]): string {
  const nested: Record<string, Record<string, string>> = {}
  for (const { tag, groupName, description } of rules) {
    if (!tag || !groupName) continue
    if (!nested[tag]) nested[tag] = {}
    nested[tag][groupName] = description
  }
  return Object.keys(nested).length === 0 ? '' : JSON.stringify(nested, null, 2)
}

/**
 * Keeps a group that is no longer in the pricing table selectable, so opening
 * the combobox on a stale rule does not silently drop its current value.
 */
function groupOptionsFor(options: string[], current: string): string[] {
  if (current && !options.includes(current)) return [current, ...options]
  return options
}

type TagSectionProps = {
  tagName: string
  items: Rule[]
  groupOptions: string[]
  onUpdate: (id: string, field: keyof Rule, val: string) => void
  onRemove: (id: string) => void
  onAdd: (tagName: string) => void
  onRemoveTag: (tagName: string) => void
  onRename: (tagName: string) => void
}

function TagSection(props: TagSectionProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(true)
  const isDefaultTag = props.tagName === DEFAULT_TAG

  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <div className='rounded-lg border'>
        <div className='flex items-center justify-between gap-2 p-3'>
          <CollapsibleTrigger
            render={
              <Button
                variant='ghost'
                className='h-auto min-w-0 justify-start whitespace-normal'
              />
            }
            aria-label={t('Groups for tag {{tag}}', { tag: props.tagName })}
          >
            {open ? (
              <ChevronUp className='h-4 w-4' />
            ) : (
              <ChevronDown className='h-4 w-4' />
            )}
            <span className='min-w-0 truncate font-semibold'>
              {props.tagName}
            </span>
            {isDefaultTag && (
              <StatusBadge variant='warning' copyable={false}>
                <AlertTriangle className='mr-1 h-3 w-3' />
                {t('Applies to users without a tag')}
              </StatusBadge>
            )}
            <StatusBadge variant='neutral' copyable={false}>
              {props.items.length} {t('groups')}
            </StatusBadge>
          </CollapsibleTrigger>
          <div className='flex shrink-0 items-center gap-1'>
            <Button
              variant='ghost'
              size='sm'
              className='h-7 w-7 p-0'
              disabled={isDefaultTag}
              title={
                isDefaultTag
                  ? t('Reserved tags cannot be renamed')
                  : t('Rename tag with cascade')
              }
              aria-label={t('Rename tag with cascade')}
              onClick={() => props.onRename(props.tagName)}
            >
              <PencilLine className='h-4 w-4' />
            </Button>
            <Button
              variant='ghost'
              size='sm'
              className='h-7 w-7 p-0'
              aria-label={t('Add group')}
              onClick={() => {
                props.onAdd(props.tagName)
                setOpen(true)
              }}
            >
              <Plus className='h-4 w-4' />
            </Button>
            <Button
              variant='ghost'
              size='sm'
              className='text-destructive h-7 w-7 p-0'
              aria-label={t('Remove tag')}
              onClick={() => props.onRemoveTag(props.tagName)}
            >
              <Trash2 className='h-4 w-4' />
            </Button>
          </div>
        </div>
        <CollapsibleContent>
          <div className='space-y-2 border-t p-3'>
            {props.items.map((item) => (
              <div key={item._id} className='flex items-center gap-2'>
                <Combobox
                  options={groupOptionsFor(
                    props.groupOptions,
                    item.groupName
                  ).map((name) => ({ value: name, label: name }))}
                  value={item.groupName}
                  onValueChange={(value) => {
                    if (value) props.onUpdate(item._id, 'groupName', value)
                  }}
                  className='w-48'
                  placeholder={t('Group name')}
                  aria-label={t('Group name')}
                />
                <Input
                  value={item.description}
                  placeholder={t('Display description')}
                  aria-label={t('Display description')}
                  onChange={(e) =>
                    props.onUpdate(item._id, 'description', e.target.value)
                  }
                  className='flex-1'
                />
                <Button
                  variant='ghost'
                  size='sm'
                  className='text-destructive h-8 w-8 shrink-0 p-0'
                  aria-label={t('Remove group')}
                  onClick={() => props.onRemove(item._id)}
                >
                  <Trash2 className='h-4 w-4' />
                </Button>
              </div>
            ))}
          </div>
        </CollapsibleContent>
      </div>
    </Collapsible>
  )
}

type TagUsableGroupsEditorProps = {
  value: string
  groupOptions: string[]
  onChange: (value: string) => void
  /**
   * Invoked after a tag rename lands. The rename is applied server-side
   * immediately, so the caller must reload options rather than rely on the
   * local draft.
   */
  onRenamed?: () => void
}

export function TagUsableGroupsEditor(props: TagUsableGroupsEditorProps) {
  const { t } = useTranslation()
  const [rules, setRules] = useState<Rule[]>(() =>
    flattenRules(safeParseJson(props.value))
  )
  const [newTagName, setNewTagName] = useState('')
  const [renameTarget, setRenameTarget] = useState<string | null>(null)

  const { onChange } = props
  const emitChange = useCallback(
    (newRules: Rule[]) => {
      setRules(newRules)
      onChange(serializeRules(newRules))
    },
    [onChange]
  )

  const updateRule = useCallback(
    (id: string, field: keyof Rule, val: string) => {
      emitChange(rules.map((r) => (r._id === id ? { ...r, [field]: val } : r)))
    },
    [rules, emitChange]
  )

  const removeRule = useCallback(
    (id: string) => emitChange(rules.filter((r) => r._id !== id)),
    [rules, emitChange]
  )

  const removeTag = useCallback(
    (tag: string) => emitChange(rules.filter((r) => r.tag !== tag)),
    [rules, emitChange]
  )

  const addRuleToTag = useCallback(
    (tag: string) => {
      emitChange([
        ...rules,
        { _id: uid(), tag, groupName: '', description: '' },
      ])
    },
    [rules, emitChange]
  )

  const addNewTag = useCallback(() => {
    const name = newTagName.trim()
    if (!name) return
    if (rules.some((r) => r.tag === name)) return
    emitChange([
      ...rules,
      { _id: uid(), tag: name, groupName: '', description: '' },
    ])
    setNewTagName('')
  }, [newTagName, rules, emitChange])

  const grouped = useMemo(() => {
    const map: Record<string, Rule[]> = {}
    const order: string[] = []
    for (const r of rules) {
      if (!r.tag) continue
      if (!map[r.tag]) {
        map[r.tag] = []
        order.push(r.tag)
      }
      map[r.tag].push(r)
    }
    return order.map((name) => ({ name, items: map[name] }))
  }, [rules])

  return (
    <Card className={sectionCardClassName}>
      <CardHeader className={sectionHeaderClassName}>
        <CardTitle>{t('Tag usable groups')}</CardTitle>
        <CardDescription>
          {t(
            'Control which groups users of a tag can see. A tag with rules fully replaces the default usable list, so User selectable does not apply to those users.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <div className='space-y-3'>
          {grouped.length === 0 ? (
            <EmptyState
              className='min-h-40'
              title={t('No tag rules yet. Add a tag below to get started.')}
            />
          ) : (
            grouped.map((group) => (
              <TagSection
                key={group.name}
                tagName={group.name}
                items={group.items}
                groupOptions={props.groupOptions}
                onUpdate={updateRule}
                onRemove={removeRule}
                onAdd={addRuleToTag}
                onRemoveTag={removeTag}
                onRename={setRenameTarget}
              />
            ))
          )}

          <div className='flex flex-wrap items-center justify-center gap-2 pt-2'>
            <Input
              value={newTagName}
              placeholder={t('Tag name')}
              aria-label={t('Tag name')}
              className='w-full sm:w-72'
              onChange={(e) => setNewTagName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  addNewTag()
                }
              }}
            />
            <Button
              variant='outline'
              onClick={addNewTag}
              disabled={newTagName.trim() === ''}
            >
              <Plus className='mr-2 h-4 w-4' />
              {t('Add tag')}
            </Button>
          </div>
        </div>
      </CardContent>

      <RenameTagDialog
        open={renameTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRenameTarget(null)
        }}
        originalName={renameTarget ?? ''}
        onRenamed={() => {
          setRenameTarget(null)
          props.onRenamed?.()
        }}
      />
    </Card>
  )
}
