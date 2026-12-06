export type UserStatusFilter = 'enabled' | 'disabled'

// 与账号状态标签及启禁用操作保持同一口径：仅 Status === 1 表示启用。
export function partitionAdminUsers<T extends { Status: number }>(users: readonly T[]): Record<UserStatusFilter, T[]> {
  const groups: Record<UserStatusFilter, T[]> = { enabled: [], disabled: [] }
  for (const user of users) {
    groups[user.Status === 1 ? 'enabled' : 'disabled'].push(user)
  }
  return groups
}
