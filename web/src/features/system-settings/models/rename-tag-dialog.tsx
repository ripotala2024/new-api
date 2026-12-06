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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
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
  previewRenameTag,
  renameTag,
  type RenameTagPreview,
} from './rename-tag-api'

// service/tag_rename.go reservedTagNames + maxTagNameLen.
const RESERVED = new Set(['default'])
const MAX_TAG_NAME_LEN = 64

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  originalName: string
  /** Called after a successful rename so the caller can reload options. */
  onRenamed?: (newName: string) => void
}

export function RenameTagDialog({
  open,
  onOpenChange,
  originalName,
  onRenamed,
}: Props) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [newName, setNewName] = useState('')
  const [preview, setPreview] = useState<RenameTagPreview | null>(null)
  const [clientError, setClientError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) {
      setNewName('')
      setPreview(null)
      setClientError(null)
    }
  }, [open])

  // Mirrors validateTagRename so the obvious rejections surface before a
  // round trip; the backend still re-validates.
  const validateClient = (value: string): string | null => {
    const trimmed = value.trim()
    if (!trimmed) return t('New tag name is required')
    if (trimmed === originalName.trim()) {
      return t('New tag name must differ from the current one')
    }
    if (RESERVED.has(originalName.trim())) {
      return t('Reserved tags cannot be renamed')
    }
    if (RESERVED.has(trimmed)) return t('Cannot rename to a reserved tag')
    if (trimmed.length > MAX_TAG_NAME_LEN) {
      return t('Tag name is too long (max {{max}})', { max: MAX_TAG_NAME_LEN })
    }
    return null
  }

  const previewMutation = useMutation({
    mutationFn: previewRenameTag,
    onSuccess: (data) => setPreview(data),
    onError: (e: Error) => toast.error(e.message),
  })

  const renameMutation = useMutation({
    mutationFn: renameTag,
    onSuccess: (data) => {
      toast.success(
        t('Tag renamed. Affected users: {{users}}', { users: data.users })
      )
      // The rename rewrote users.tag and the TagUsableGroups option
      // server-side, so the cached options must be refetched.
      queryClient.invalidateQueries({ queryKey: ['system-options'] })
      onRenamed?.(newName.trim())
      onOpenChange(false)
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const handlePreview = () => {
    const err = validateClient(newName)
    if (err) {
      setClientError(err)
      setPreview(null)
      return
    }
    setClientError(null)
    previewMutation.mutate({
      old_name: originalName.trim(),
      new_name: newName.trim(),
    })
  }

  const handleConfirm = () => {
    if (!preview) return
    renameMutation.mutate({
      old_name: originalName.trim(),
      new_name: newName.trim(),
      dry_run: false,
    })
  }

  const canConfirm =
    !!preview &&
    preview.name_valid &&
    !preview.new_conflict &&
    !renameMutation.isPending

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (renameMutation.isPending) return
        onOpenChange(next)
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('Rename tag')}</DialogTitle>
          <DialogDescription>
            {t(
              'This updates the tag on every user that carries it, and renames its key in the tag usable groups config.'
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-4'>
          <div className='space-y-2'>
            <Label>{t('Current tag name')}</Label>
            <Input value={originalName} disabled />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='rename-tag-new-name'>{t('New tag name')}</Label>
            <Input
              id='rename-tag-new-name'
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
              {preview.new_conflict ? (
                <p className='text-destructive text-sm'>
                  {t('That tag name already exists. Pick another one.')}
                </p>
              ) : (
                <p className='text-sm'>
                  {t('Affected users: {{count}}', {
                    count: preview.affected_users,
                  })}
                </p>
              )}
              {!preview.name_valid && !preview.new_conflict && (
                <p className='text-destructive text-sm'>
                  {t('Tag name is not valid')}
                </p>
              )}
            </div>
          )}
        </div>

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => onOpenChange(false)}
            disabled={renameMutation.isPending}
          >
            {t('Cancel')}
          </Button>
          {preview ? (
            <Button onClick={handleConfirm} disabled={!canConfirm}>
              {renameMutation.isPending ? t('Loading...') : t('Confirm rename')}
            </Button>
          ) : (
            <Button
              onClick={handlePreview}
              disabled={previewMutation.isPending}
            >
              {previewMutation.isPending
                ? t('Loading...')
                : t('Preview impact')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
