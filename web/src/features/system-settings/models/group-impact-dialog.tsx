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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, ChevronUp } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import {
  BUCKET_BECOME_EMPTY,
  BUCKET_HEAD_BROKEN,
  GROUP_IMPACT_DELETE,
  deleteGroup,
  getGroupImpact,
  type GroupImpactKind,
} from './group-impact-api'

function ConsequenceBadge({ bucket }: { bucket: string }) {
  const { t } = useTranslation()
  if (bucket === BUCKET_BECOME_EMPTY) {
    return <Badge variant='secondary'>{t('Will have no group')}</Badge>
  }
  if (bucket === BUCKET_HEAD_BROKEN) {
    return <Badge variant='destructive'>{t('Will stop working')}</Badge>
  }
  return <Badge variant='outline'>{bucket}</Badge>
}

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  groupName: string
  kind: GroupImpactKind
  /**
   * Called once the change is agreed to. For 'delete' the backend has already
   * cascaded; for 'unselect' nothing has been sent and the caller is expected
   * to flip local state only.
   */
  onConfirmed: () => void
}

export function GroupImpactDialog({
  open,
  onOpenChange,
  groupName,
  kind,
  onConfirmed,
}: Props) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [expanded, setExpanded] = useState(false)

  const isDelete = kind === GROUP_IMPACT_DELETE

  useEffect(() => {
    if (!open) setExpanded(false)
  }, [open])

  const impactQuery = useQuery({
    queryKey: ['group-impact', groupName, kind],
    queryFn: () => getGroupImpact({ group_name: groupName, kind }),
    enabled: open && groupName !== '',
    staleTime: 0,
    gcTime: 0,
    retry: false,
  })

  const deleteMutation = useMutation({
    mutationFn: deleteGroup,
    onSuccess: (data) => {
      toast.success(
        t('Group deleted. Affected tokens: {{tokens}}, users: {{users}}', {
          tokens: data.tokens,
          users: data.users,
        })
      )
      // The cascade rewrote server-side options; refetch so the form is not
      // left holding the deleted group and re-adding it on the next save.
      queryClient.invalidateQueries({ queryKey: ['system-options'] })
      onConfirmed()
      onOpenChange(false)
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const handleConfirm = () => {
    // Unselecting does not call the backend: the group itself is kept and the
    // change rides along with the page's Save button, which is what keeps the
    // action reversible. Cascading here would make a reversible edit permanent.
    if (!isDelete) {
      onConfirmed()
      onOpenChange(false)
      return
    }
    deleteMutation.mutate({ group_name: groupName, dry_run: false })
  }

  const impact = impactQuery.data
  const criticalCount = isDelete
    ? (impact?.tokens_become_empty ?? 0)
    : (impact?.tokens_head_broken ?? 0)
  const remainOthers = impact?.tokens_remain_others ?? 0
  const criticalRows = impact?.critical ?? []
  const isEmptyImpact = !!impact && impact.tokens === 0 && impact.users === 0
  const submitting = deleteMutation.isPending

  let confirmLabel = isDelete ? t('Confirm delete') : t('Confirm unselect')
  if (submitting) confirmLabel = t('Loading...')

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (submitting) return
        onOpenChange(next)
      }}
    >
      <DialogContent className='sm:max-w-2xl'>
        <DialogHeader>
          <DialogTitle>
            {isDelete
              ? t('Delete group "{{name}}"', { name: groupName })
              : t('Unselect "User selectable" for "{{name}}"', {
                  name: groupName,
                })}
          </DialogTitle>
          <DialogDescription>
            {isDelete
              ? t(
                  'This removes the group from tokens and settings, and resets affected users to the default group. This operation cannot be undone.'
                )
              : t(
                  'The group itself is kept. This only hides it from user selection, and can be reverted by re-checking the box.'
                )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-3'>
          {impactQuery.isPending && (
            <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
          )}

          {impactQuery.isError && (
            <p className='text-destructive text-sm'>
              {t('Failed to analyze group impact')}
            </p>
          )}

          {isEmptyImpact && (
            <p className='text-muted-foreground text-sm'>
              {t('No tokens or users currently reference this group.')}
            </p>
          )}

          {impact && !isEmptyImpact && (
            <div className='space-y-1.5 rounded-md border p-3'>
              <p className='text-sm font-medium'>{t('Impact preview')}</p>
              <p className='text-sm'>
                {t('Affected tokens: {{count}}', { count: impact.tokens })}
              </p>
              <p className='text-muted-foreground pl-4 text-sm'>
                {t('Still have other groups: {{count}}', {
                  count: remainOthers,
                })}
              </p>
              <p className='text-muted-foreground pl-4 text-sm'>
                {isDelete
                  ? t('Will have no group left: {{count}}', {
                      count: criticalCount,
                    })
                  : t('Primary group becomes unusable: {{count}}', {
                      count: criticalCount,
                    })}
              </p>
              {isDelete && (
                <p className='text-sm'>
                  {t('Affected users: {{count}}', { count: impact.users })}
                </p>
              )}
              <p className='text-sm'>
                {t('Affected settings: {{names}}', {
                  names:
                    impact.options.length > 0
                      ? impact.options.join(', ')
                      : t('(none)'),
                })}
              </p>
            </div>
          )}

          {/* The consequence has to be spelled out, otherwise the admin has no
              basis to judge: emptied tokens change billing ratio, and
              head-broken tokens stop working entirely. */}
          {impact && criticalCount > 0 && (
            <p className='rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm text-amber-700 dark:text-amber-400'>
              {isDelete
                ? t(
                    "Tokens left without any group will fall back to their owner's default group for billing, which may change the applied ratio."
                  )
                : t(
                    'For these tokens the group being unselected is their primary group, so requests will be rejected before multi-group fallback can apply. Re-checking "User selectable" restores them.'
                  )}
            </p>
          )}

          {criticalRows.length > 0 && (
            <div>
              <Button
                variant='ghost'
                size='sm'
                onClick={() => setExpanded((v) => !v)}
              >
                {expanded ? (
                  <ChevronUp className='mr-2 h-4 w-4' />
                ) : (
                  <ChevronDown className='mr-2 h-4 w-4' />
                )}
                {expanded
                  ? t('Hide affected tokens')
                  : t('Show tokens needing attention ({{count}})', {
                      count: criticalRows.length,
                    })}
              </Button>

              {expanded && (
                <div className='mt-2 max-h-60 overflow-y-auto rounded-md border'>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('Token')}</TableHead>
                        <TableHead>{t('Owner')}</TableHead>
                        <TableHead>{t('Consequence')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {criticalRows.map((row) => (
                        <TableRow key={row.id}>
                          <TableCell>
                            {row.name || (
                              <span className='text-muted-foreground'>-</span>
                            )}
                          </TableCell>
                          <TableCell>{row.username}</TableCell>
                          <TableCell>
                            <ConsequenceBadge bucket={row.bucket} />
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>

                  {/* Say where the rest went: the list only holds the heavy
                      buckets, so the numbers would otherwise look short. */}
                  {remainOthers > 0 && (
                    <p className='text-muted-foreground p-2 text-xs'>
                      {t(
                        'The other {{count}} tokens still have usable groups and are unaffected.',
                        { count: remainOthers }
                      )}
                    </p>
                  )}
                  {impact?.critical_truncated && (
                    <p className='text-muted-foreground p-2 text-xs'>
                      {t('Only the first {{count}} are listed.', {
                        count: criticalRows.length,
                      })}
                    </p>
                  )}
                </div>
              )}
            </div>
          )}
        </div>

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => onOpenChange(false)}
            disabled={submitting}
          >
            {t('Cancel')}
          </Button>
          <Button
            variant={isDelete ? 'destructive' : 'default'}
            onClick={handleConfirm}
            disabled={impactQuery.isPending || submitting}
          >
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
