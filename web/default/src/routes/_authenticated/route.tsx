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
import { createFileRoute, redirect } from '@tanstack/react-router'

import { AuthenticatedLayout } from '@/components/layout'
import { getSelf } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

// 上次成功复验 session 的时间戳（0 表示尚未验证）。
// 用 TTL 复验替代"整会话只验一次"：管理员改用户 role/分组后，
// 目标用户无需重登，TTL 到期后的下一次导航即会 getSelf 回写最新 role，
// 令"所有令牌"等依赖 role 的 UI 及时刷新。安全由后端鉴权兜底，此处仅为体验。
let lastVerifiedAt = 0
const VERIFY_TTL_MS = 30_000

export const Route = createFileRoute('/_authenticated')({
  beforeLoad: async ({ location }) => {
    const { auth } = useAuthStore.getState()

    // 如果本地没有用户信息，直接跳转登录页
    if (!auth.user) {
      throw redirect({
        to: '/sign-in',
        search: { redirect: location.href },
      })
    }

    // 本地有用户信息，TTL 过期则复验 session 并刷新用户信息
    if (Date.now() - lastVerifiedAt > VERIFY_TTL_MS) {
      // 仅 401 视为 session 失效；网络错误/超时/5xx 返回 null 放行，下次导航重验
      const res = await getSelf().catch((err: unknown) =>
        (err as { response?: { status?: number } })?.response?.status === 401
          ? { success: false }
          : null
      )
      if (res?.success && res.data) {
        // 验证成功，更新用户信息（role/分组等可能已被管理员变更）
        auth.setUser(res.data)
        lastVerifiedAt = Date.now()
      } else if (res) {
        // 验证失败，清除本地缓存并跳转登录页
        auth.reset()
        throw redirect({
          to: '/sign-in',
          search: { redirect: location.href },
        })
      }
      // res === null（网络错误/5xx）：放行且不更新时间戳，下次导航再试
    }
  },
  component: AuthenticatedLayout,
})
