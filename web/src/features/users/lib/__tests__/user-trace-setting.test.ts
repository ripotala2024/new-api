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
import { describe, expect, it } from 'vitest'

import {
  transformFormDataToPayload,
  transformUserToFormDefaults,
  type UserFormValues,
} from '../user-form'
import type { User } from '../../types'

const user = (overrides: Partial<User> = {}): User =>
  ({
    id: 7,
    username: 'alice',
    display_name: 'Alice',
    role: 1,
    quota: 5_000_000,
    group: 'default',
    remark: '',
    ...overrides,
  }) as User

const formValues = (overrides: Partial<UserFormValues> = {}): UserFormValues =>
  ({
    username: 'alice',
    display_name: 'Alice',
    password: '',
    role: 1,
    quota_dollars: 10,
    group: 'default',
    remark: '',
    record_ip_log: false,
    record_trace: false,
    admin_permissions: {},
    ...overrides,
  }) as UserFormValues

// record_trace 门控 /api/traces：controller/trace_query.go 在 !setting.RecordTrace
// 时直接 403「当前账号未开启会话轨迹」。迁移时漏了这个字段，会话轨迹页因此对
// 任何用户都永久不可用 —— 页面、路由、后端全在，但管理员无法开启。
// classic 的 EditUserModal.jsx 有这个开关，新版抽屉没有。
describe('record_trace survives the user form round trip', () => {
  it('is read out of the user setting JSON', () => {
    const defaults = transformUserToFormDefaults(
      user({ setting: JSON.stringify({ record_trace: true }) })
    )
    expect(defaults.record_trace).toBe(true)
  })

  it('defaults to false when the setting JSON omits it', () => {
    const defaults = transformUserToFormDefaults(
      user({ setting: JSON.stringify({ record_ip_log: true }) })
    )
    expect(defaults.record_trace).toBe(false)
    expect(defaults.record_ip_log).toBe(true)
  })

  it('defaults to false when the setting JSON is malformed', () => {
    // 解析失败必须兜底为 false，抛错会打挂整个编辑抽屉。
    const defaults = transformUserToFormDefaults(user({ setting: '{broken' }))
    expect(defaults.record_trace).toBe(false)
  })

  // 这条是核心：payload 里缺这个键，开关在 UI 上点得动但存不下去。
  it('is sent on update', () => {
    const payload = transformFormDataToPayload(
      formValues({ record_trace: true }),
      7
    )
    expect(payload.record_trace).toBe(true)
  })

  // 后端用 *bool 接收（controller/user.go 的 UpdateUserRequest），
  // nil 表示「不改」。显式关闭必须发 false 而不是被 omitempty 丢掉，
  // 否则关不掉已开启的用户。
  it('an explicit false is still sent, not dropped', () => {
    const payload = transformFormDataToPayload(
      formValues({ record_trace: false }),
      7
    )
    expect(payload).toHaveProperty('record_trace', false)
  })
})
