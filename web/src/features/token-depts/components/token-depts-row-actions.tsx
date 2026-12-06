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
import type { Row } from '@tanstack/react-table'
import { Edit, KeyRound, Stethoscope, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { DataTableRowActionMenu } from '@/components/data-table/core/row-action-menu'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'

import type { TokenDeptWithCount } from '../types'
import { useTokenDepts } from './token-depts-provider'

type TokenDeptRowActionsProps = {
  row: Row<TokenDeptWithCount>
}

export function TokenDeptRowActions({ row }: TokenDeptRowActionsProps) {
  const { t } = useTranslation()
  const { setOpen, setCurrentRow } = useTokenDepts()
  const dept = row.original

  const openDialog = (dialog: 'update' | 'tokens' | 'diagnose' | 'delete') => {
    setCurrentRow(dept)
    setOpen(dialog)
  }

  return (
    <DataTableRowActionMenu
      ariaLabel={t('Open menu')}
      contentClassName='w-[200px]'
      modal={false}
    >
      <DropdownMenuItem onClick={() => openDialog('update')}>
        {t('Edit')}
        <DropdownMenuShortcut>
          <Edit size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
      <DropdownMenuItem onClick={() => openDialog('tokens')}>
        {t('Manage Dept Keys')}
        <DropdownMenuShortcut>
          <KeyRound size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
      <DropdownMenuItem onClick={() => openDialog('diagnose')}>
        {t('Diagnose')}
        <DropdownMenuShortcut>
          <Stethoscope size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem
        variant='destructive'
        onClick={() => openDialog('delete')}
      >
        {t('Delete')}
        <DropdownMenuShortcut>
          <Trash2 size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
    </DataTableRowActionMenu>
  )
}
