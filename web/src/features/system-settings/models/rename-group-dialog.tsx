import { useState, useEffect, useMemo } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  previewRenameGroup,
  renameGroup,
  type RenameGroupPreview,
} from './rename-group-api'

const RESERVED = new Set(['default', 'auto'])

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  originalName: string
  onSuccess?: () => void
}

export function RenameGroupDialog({
  open,
  onOpenChange,
  originalName,
  onSuccess,
}: Props) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [newName, setNewName] = useState('')
  const [preview, setPreview] = useState<RenameGroupPreview | null>(null)
  const [clientError, setClientError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) {
      setNewName('')
      setPreview(null)
      setClientError(null)
    }
  }, [open])

  const validateClient = (n: string): string | null => {
    const trimmed = n.trim()
    if (!trimmed) return t('New group name is required')
    if (trimmed === originalName) return t('New name equals original')
    if (RESERVED.has(trimmed)) {
      return t('Cannot rename to reserved group')
    }
    if (RESERVED.has(originalName)) {
      return t('Cannot rename reserved group')
    }
    if (trimmed.includes(',')) return t('Group name cannot contain comma')
    if (trimmed.length > 64) return t('Name too long (max 64)')
    return null
  }

  const previewMutation = useMutation({
    mutationFn: previewRenameGroup,
    onSuccess: (data) => setPreview(data),
    onError: (e: Error) => toast.error(e.message),
  })

  const renameMutation = useMutation({
    mutationFn: renameGroup,
    onSuccess: (data) => {
      toast.success(
        t('Rename succeeded. Affected tokens: {{tokens}}', data)
      )
      queryClient.invalidateQueries({ queryKey: ['system-options'] })
      onSuccess?.()
      onOpenChange(false)
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const handlePreview = () => {
    const err = validateClient(newName)
    if (err) {
      setClientError(err)
      return
    }
    setClientError(null)
    previewMutation.mutate({
      old_name: originalName,
      new_name: newName.trim(),
    })
  }

  const handleConfirm = () => {
    if (!preview) return
    renameMutation.mutate({
      old_name: originalName,
      new_name: newName.trim(),
      dry_run: false,
    })
  }

  const validationMessage = useMemo<string | null>(() => {
    if (!preview) return null
    const v = preview.validation
    if (!v.name_format_valid) return t('Group name format invalid')
    if (v.is_reserved) return t('Cannot rename reserved group')
    if (v.new_conflict) return t('Target group already exists')
    return null
  }, [preview, t])

  const validationWarning = useMemo<string | null>(() => {
    if (!preview) return null
    if (!preview.validation.old_exists) {
      return t('Original group is not currently used in the system')
    }
    return null
  }, [preview, t])

  const canConfirm =
    !!preview &&
    preview.validation.name_format_valid &&
    !preview.validation.is_reserved &&
    !preview.validation.new_conflict &&
    !renameMutation.isPending

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('Rename group')}</DialogTitle>
          <DialogDescription>
            {t(
              'This will cascade-update tokens, users, channels, abilities and JSON config that reference the old name.'
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-4'>
          <div className='space-y-2'>
            <Label>{t('Original group name')}</Label>
            <Input value={originalName} disabled />
          </div>
          <div className='space-y-2'>
            <Label>{t('New group name')}</Label>
            <Input
              value={newName}
              onChange={(e) => {
                setNewName(e.target.value)
                setPreview(null)
                setClientError(null)
              }}
              autoFocus
            />
            {clientError && (
              <p className='text-destructive text-sm'>{clientError}</p>
            )}
          </div>

          {preview && (
            <div className='space-y-2 rounded-md border p-3'>
              <p className='text-sm font-medium'>{t('Impact preview')}</p>

              {validationMessage && (
                <p className='text-destructive text-sm'>{validationMessage}</p>
              )}
              {validationWarning && (
                <p className='text-sm text-amber-600 dark:text-amber-400'>
                  {validationWarning}
                </p>
              )}

              <p className='text-sm'>
                {t('Affected tokens: {{count}}', {
                  count: preview.affected.tokens,
                })}
              </p>
              <p className='text-sm'>
                {t('Affected users: {{count}}', {
                  count: preview.affected.users,
                })}
              </p>
              <p className='text-sm'>
                {t('Affected channels: {{count}}', {
                  count: preview.affected.channels,
                })}
              </p>
              <p className='text-sm'>
                {t('Affected abilities: {{count}}', {
                  count: preview.affected.abilities,
                })}
              </p>
              <p className='text-sm'>
                {t('Affected options: {{names}}', {
                  names:
                    preview.affected.options.length > 0
                      ? preview.affected.options.join(', ')
                      : t('(none)'),
                })}
              </p>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant='outline' onClick={() => onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          {!preview ? (
            <Button
              onClick={handlePreview}
              disabled={previewMutation.isPending}
            >
              {previewMutation.isPending ? t('Loading...') : t('Preview impact')}
            </Button>
          ) : (
            <Button onClick={handleConfirm} disabled={!canConfirm}>
              {renameMutation.isPending
                ? t('Loading...')
                : t('Confirm rename')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
