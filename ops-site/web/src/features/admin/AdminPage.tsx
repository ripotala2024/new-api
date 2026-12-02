import { useState } from 'react'
import { PageHeader, Segmented } from '../../components/ui'
import { AuditTab } from './AuditTab'
import { RolesTab } from './RolesTab'
import type { AdminTabKey } from './types'
import { UsersTab } from './UsersTab'

const TAB_OPTIONS: ReadonlyArray<readonly [AdminTabKey, string]> = [
  ['users', '用户管理'],
  ['roles', '角色管理'],
  ['audit', '审计日志'],
]

export function AdminPage() {
  const [tab, setTab] = useState<AdminTabKey>('users')

  return (
    <>
      <PageHeader
        title="用户与角色"
        description="管理运维账号、角色功能权限矩阵与写操作审计日志（仅超级管理员可访问）。"
      />
      <Segmented<AdminTabKey>
        ariaLabel="管理控制台分类"
        value={tab}
        options={TAB_OPTIONS}
        onChange={setTab}
      />
      {tab === 'users' && <UsersTab />}
      {tab === 'roles' && <RolesTab />}
      {tab === 'audit' && <AuditTab />}
    </>
  )
}
