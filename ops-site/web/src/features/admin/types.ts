export const ADMIN_API = '/admin/api'

export type AdminTabKey = 'users' | 'roles' | 'audit'

// 后端 authz.UserWithRole 无 json tag，字段按 Go 导出名 PascalCase 序列化。
export type AdminUser = {
  ID: number
  Username: string
  RealName: string
  RoleID: number
  Status: number
  CreatedAt: number
  UpdatedAt: number
  RoleName: string
}

export type PermLevel = 'none' | 'read' | 'write'

export type RolePerm = {
  feature_id: string
  level: string
}

export type AdminRole = {
  id: number
  name: string
  created_at: number
  updated_at: number
  perms: RolePerm[] | null
  user_count: number
}

export type AdminFeature = {
  id: string
  title: string
  group?: string
  group_order?: number
  description?: string
  levels?: PermLevel[]
  level_labels?: Partial<Record<PermLevel, string>>
  kind?: 'feature' | 'linked-site' | 'ops-site' | string
  site_id?: number
  enabled?: boolean
}

// 后端 authz.AuditEntry 无 json tag，字段按 Go 导出名 PascalCase 序列化。
export type AuditEntry = {
  TS: number
  Username: string
  RealName: string
  FeatureID: string
  Method: string
  Path: string
  Station: string
  StatusCode: number
  Detail: string
}

export type UsersResponse = {
  users: AdminUser[] | null
}

export type RolesResponse = {
  roles: AdminRole[] | null
}

export type FeaturesResponse = {
  features: AdminFeature[] | null
}

export type AuditResponse = {
  entries: AuditEntry[] | null
}
