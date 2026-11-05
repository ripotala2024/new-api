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
import { TokenDeptsDeleteDialog } from './token-depts-delete-dialog'
import { TokenDeptsDiagnoseAllDialog } from './token-depts-diagnose-all-dialog'
import { TokenDeptsDiagnoseDialog } from './token-depts-diagnose-dialog'
import { TokenDeptsManageKeysDialog } from './token-depts-manage-keys-dialog'
import { TokenDeptsMutateDrawer } from './token-depts-mutate-drawer'
import { useTokenDepts } from './token-depts-provider'

export function TokenDeptsDialogs() {
  const { open, setOpen, currentRow, setCurrentRow } = useTokenDepts()

  // Clearing currentRow is deferred so the dialog's closing animation still has
  // its data to render; immediate clearing flashes empty content.
  const closeRowDialog = (isOpen: boolean) => {
    if (!isOpen) {
      setOpen(null)
      setTimeout(() => setCurrentRow(null), 300)
    }
  }

  return (
    <>
      <TokenDeptsMutateDrawer
        key='token-dept-create'
        open={open === 'create'}
        onOpenChange={(isOpen) => setOpen(isOpen ? 'create' : null)}
      />

      <TokenDeptsDiagnoseAllDialog
        key='token-dept-diagnose-all'
        open={open === 'diagnose-all'}
        onOpenChange={(isOpen) => setOpen(isOpen ? 'diagnose-all' : null)}
      />

      {currentRow && (
        <>
          <TokenDeptsMutateDrawer
            key={`token-dept-update-${currentRow.id}`}
            open={open === 'update'}
            onOpenChange={closeRowDialog}
            currentRow={currentRow}
          />

          <TokenDeptsManageKeysDialog
            key={`token-dept-keys-${currentRow.id}`}
            open={open === 'tokens'}
            onOpenChange={closeRowDialog}
            dept={currentRow}
          />

          <TokenDeptsDiagnoseDialog
            key={`token-dept-diagnose-${currentRow.id}`}
            open={open === 'diagnose'}
            onOpenChange={closeRowDialog}
            dept={currentRow}
          />

          <TokenDeptsDeleteDialog
            key={`token-dept-delete-${currentRow.id}`}
            open={open === 'delete'}
            onOpenChange={closeRowDialog}
            dept={currentRow}
          />
        </>
      )}
    </>
  )
}
