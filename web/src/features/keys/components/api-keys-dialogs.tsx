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
import { ApiKeysDeleteDialog } from './api-keys-delete-dialog'
import { ApiKeysMutateDrawer } from './api-keys-mutate-drawer'
import { useApiKeys } from './api-keys-provider'
import { AdjustQuotaDialog } from './dialogs/adjust-quota-dialog'
import { CCSwitchDialog } from './dialogs/cc-switch-dialog'

export function ApiKeysDialogs() {
  const {
    open,
    setOpen,
    currentRow,
    resolvedKey,
    view,
    isAdmin,
    triggerRefresh,
  } = useApiKeys()

  return (
    <>
      <ApiKeysMutateDrawer
        open={open === 'create' || open === 'update'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        currentRow={open === 'update' ? currentRow || undefined : undefined}
      />
      <ApiKeysDeleteDialog />
      <CCSwitchDialog
        open={open === 'cc-switch'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        tokenKey={resolvedKey}
      />
      <AdjustQuotaDialog
        open={open === 'adjust-quota'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        apiKey={currentRow}
        // 与 classic 同样的双重判定：仅"所有令牌"视图且确实是管理员时才打
        // admin 端点。普通用户在自己的列表里改自己的令牌走 /api/token/:id/quota。
        useAdminEndpoint={view === 'all' && isAdmin}
        onAdjusted={triggerRefresh}
      />
    </>
  )
}
