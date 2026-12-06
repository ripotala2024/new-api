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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { checkIsActive } from '@/components/layout/lib/url-utils'
import { invalidateModelPricing } from '@/features/model-pricing/api'
import {
  parseSidebarModulesAdmin,
  serializeSidebarModulesAdmin,
} from '@/features/system-settings/maintenance/config'
import {
  MODEL_PRICING_ISSUES_QUERY_KEY,
  type ModelPricingIssue,
} from '@/features/system-settings/models/pricing-issues'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { useSidebarConfig } from '../use-sidebar-config'
import { useSidebarData } from '../use-sidebar-data'
import { useSidebarView } from '../use-sidebar-view'

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

function sidebarFor(admin?: object, user?: object, canConfigure = true) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    SidebarModulesAdmin: admin ? JSON.stringify(admin) : '',
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: 1,
    permissions: { sidebar_settings: canConfigure },
    sidebar_modules: user ? JSON.stringify(user) : '',
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const result = renderHook(
    () => useSidebarConfig(useSidebarData().navGroups),
    { wrapper: Wrapper }
  )
  return result
}

describe('security sidebar visibility', () => {
  it('old configurations show Security & Access immediately after Profile and keep API Keys', () => {
    const { result } = sidebarFor(
      { personal: { enabled: true, personal: true, topup: true } },
      { personal: { enabled: true, personal: true } }
    )
    expect(
      result.current
        .find((group) => group.id === 'personal')
        ?.items.map((item) => item.title)
    ).toEqual(['Wallet', 'Profile', 'Security & Access'])
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'API Keys')
    ).toBe(true)
  })
  it.each([
    [{ personal: { enabled: true, security: false } }, undefined],
    [{ personal: { enabled: false } }, { personal: { security: true } }],
    [undefined, { personal: { enabled: true, security: false } }],
    [undefined, { personal: { enabled: false } }],
  ])(
    'admin or user disablement hides Security & Access (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => item.title === 'Security & Access')
      ).toBe(false)
    }
  )
  it('users without sidebar configuration permission retain the admin view', () => {
    const { result } = sidebarFor(
      undefined,
      { personal: { security: false } },
      false
    )
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Security & Access')
    ).toBe(true)
  })
})

describe('audit log sidebar entry', () => {
  it('admin settings default Audit Logs to visible and preserve its independent toggle when saved', () => {
    const config = parseSidebarModulesAdmin(
      '{"console":{"enabled":true,"log":true}}'
    )
    expect(config.console.audit).toBe(true)
    config.console.audit = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    const { result } = sidebarFor(saved)
    const titles = result.current
      .flatMap((group) => group.items)
      .map((item) => item.title)
    expect(titles).not.toContain('Audit Logs')
    expect(titles).toContain('Usage Logs')
  })

  it('legacy configurations show a separate Audit Logs link immediately after Usage Logs', () => {
    const { result } = sidebarFor(
      { console: { enabled: true, log: true } },
      { console: { enabled: true, log: true } }
    )
    const items =
      result.current.find((group) => group.id === 'general')?.items ?? []
    const usageIndex = items.findIndex((item) => item.title === 'Usage Logs')
    expect(items[usageIndex + 1]).toMatchObject({
      title: 'Audit Logs',
      url: '/usage-logs/audit',
    })
    const selected = items.filter((item) =>
      checkIsActive('/usage-logs/audit', item)
    )
    expect(selected.map((item) => item.title)).toEqual(['Audit Logs'])
  })

  it.each([
    [{ console: { enabled: true, audit: false } }, undefined],
    [{ console: { enabled: false } }, { console: { audit: true } }],
    [undefined, { console: { enabled: true, audit: false } }],
    [undefined, { console: { enabled: false } }],
  ])(
    'admin and personal visibility rules can hide Audit Logs (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => item.title === 'Audit Logs')
      ).toBe(false)
    }
  )

  it('hiding Usage Logs does not hide the independently configured Audit Logs entry', () => {
    const { result } = sidebarFor({ console: { enabled: true, log: false } })
    const titles = result.current
      .flatMap((group) => group.items)
      .map((item) => item.title)
    expect(titles).not.toContain('Usage Logs')
    expect(titles).toContain('Audit Logs')
  })
})

describe('consumption rankings sidebar entry', () => {
  // 回归：浏览器验收发现未配置过边栏的站点看不到该入口。
  // 原因是 DEFAULT_SIDEBAR_MODULES.console 漏了 ranking 键，而
  // isModuleEnabled 按 `=== true` 判定，undefined 一律视为关闭。
  // 站点只要没存过 SidebarModulesAdmin（全新装机即如此），
  // 页面与路由都在、却无从进入。
  it('sites without a stored admin configuration still see Consumption Rankings', () => {
    const { result } = sidebarFor(undefined, undefined)
    expect(
      result.current
        .flatMap((group) => group.items)
        .map((item) => item.title)
    ).toContain('Consumption Rankings')
  })

  // 后端 generateDefaultSidebarConfig 的 console 段同样含 ranking:true。
  // 存了部分键的老配置经 mergeWithDefaultSidebarModules 补全后也要可见。
  it('legacy admin configurations missing the ranking key fall back to visible', () => {
    const { result } = sidebarFor({
      console: { enabled: true, detail: true, token: true, log: true },
    })
    expect(
      result.current
        .flatMap((group) => group.items)
        .map((item) => item.title)
    ).toContain('Consumption Rankings')
  })

  it.each([
    [{ console: { enabled: true, ranking: false } }, undefined],
    [{ console: { enabled: false } }, { console: { ranking: true } }],
    [undefined, { console: { enabled: true, ranking: false } }],
  ])(
    'explicit admin or user disablement still hides Consumption Rankings (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => item.title === 'Consumption Rankings')
      ).toBe(false)
    }
  )
})

describe('bills sidebar entry', () => {
  it('fills the missing Bills toggle in legacy configuration and preserves an explicit setting', () => {
    const config = parseSidebarModulesAdmin('{"admin":{"enabled":true}}')
    expect(config.admin.bill).toBe(true)
    config.admin.bill = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    expect(saved.admin.bill).toBe(false)
  })

  it.each([
    [undefined, undefined, true],
    [{ admin: { enabled: true } }, { admin: { enabled: true } }, true],
    [{ admin: { enabled: true, bill: false } }, { admin: { bill: true } }, false],
    [undefined, { admin: { enabled: true, bill: false } }, false],
  ])('applies global and personal Bills visibility (%j, %j)', (admin, user, visible) => {
    const { result } = sidebarFor(admin, user)
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Bills')
    ).toBe(visible)
  })
})

describe('settings form can toggle every runtime console module', () => {
  // 回归：设置页按 sectionConfig 的键动态渲染开关，所以表单默认值
  // (SIDEBAR_MODULES_DEFAULT) 缺的键就没有开关。入口照常显示 ——
  // 运行时的 mergeWithDefaultSidebarModules 会补默认值 ——
  // 但管理员没有任何办法关掉它。实测保存后 option 表里确实没有这两个键。
  it.each(['ranking', 'trace'])(
    'the %s module has a form toggle, so an admin can turn it off',
    (moduleKey) => {
      const defaults = parseSidebarModulesAdmin('')
      expect(defaults.console[moduleKey]).toBe(true)
    }
  )

  it('turning ranking off in the settings form actually hides Consumption Rankings', () => {
    const config = parseSidebarModulesAdmin('')
    config.console.ranking = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    const { result } = sidebarFor(saved)
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Consumption Rankings')
    ).toBe(false)
  })

  // Session Trajectory 另有一层 hidden 条件：localStorage 的 status.enable_trace
  // 必须为 true。默认 stub 让 getItem 返回 null，入口本就不可见，
  // 不先把 enable_trace 打开，「关掉后隐藏」的断言会恒真 —— 一个虚假覆盖。
  // （首版就是这样写的，注入「parse 强制 true」的变异后 ranking 转红而 trace 不转，
  // 才发现断言压根没触达 module 判定。）
  it('turning trace off in the settings form actually hides Session Trajectory', () => {
    vi.stubGlobal('localStorage', {
      getItem: (k: string) =>
        k === 'status' ? JSON.stringify({ enable_trace: true }) : null,
      setItem: () => undefined,
      removeItem: () => undefined,
    })

    const enabled = sidebarFor(parseSidebarModulesAdmin(''))
    expect(
      enabled.result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Session Trajectory')
    ).toBe(true)
    cleanup()
    useAuthStore.getState().auth.reset()

    const config = parseSidebarModulesAdmin('')
    config.console.trace = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    const { result } = sidebarFor(saved)
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Session Trajectory')
    ).toBe(false)
  })

  // 表单默认值与运行时默认值的 console 段必须键集合一致：
  // 运行时多出的键 = 关不掉的入口；表单多出的键 = 存了一个没人消费的开关。
  it('form defaults and runtime defaults expose the same console modules', () => {
    const formKeys = Object.keys(parseSidebarModulesAdmin('').console).sort()
    // 运行时默认值不直接导出，用「空 admin 配置下可见的 console 入口」反推不可靠
    // （部分入口另有 hidden 条件），所以直接断言表单侧包含运行时在判定的那几个。
    for (const key of [
      'enabled',
      'detail',
      'token',
      'log',
      'audit',
      'ranking',
      'trace',
      'midjourney',
      'task',
    ]) {
      expect(formKeys).toContain(key)
    }
  })
})

describe('model pricing badge', () => {
  function issue(modelName: string, pluginKey: string): ModelPricingIssue {
    return {
      model_name: modelName,
      plugin_key: pluginKey,
      plugin_name: pluginKey,
      reason: 'unconfigured',
    }
  }

  /** Lists the sidebar entries of the current view that carry a badge. */
  function BadgedEntries() {
    const { navGroups } = useSidebarView()
    const entries = navGroups
      .flatMap((group) => group.items)
      .flatMap((item) => [item, ...(item.items ?? [])])
      .filter((item) => item.badge)
    return (
      <ul aria-label='Badged entries'>
        {entries.map((item) => (
          <li key={item.title}>{`${item.title}: ${item.badge}`}</li>
        ))}
      </ul>
    )
  }

  async function renderSidebar(
    path: string,
    role: number,
    issues: () => ModelPricingIssue[]
  ) {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data: url === '/api/option/model_pricing/issues' ? issues() : {},
      },
    }))
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    client.setQueryData(['status'], { SidebarModulesAdmin: '' })
    useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role })
    const router = createRouter({
      routeTree: createRootRoute({ component: BadgedEntries }),
      history: createMemoryHistory({ initialEntries: [path] }),
    })
    await router.load()
    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
    return { client, get }
  }

  function badgedEntries() {
    return screen
      .getByRole('list', { name: 'Badged entries' })
      .querySelectorAll('li')
  }

  it('counts each task model once on the System Settings entry of the main sidebar', async () => {
    await renderSidebar('/dashboard/overview', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
      issue('shared-video', 'alpha'),
      issue('shared-video', 'beta'),
    ])

    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(1)
  })

  it('inside System Settings shows the count on Billing & Payment and Model Pricing', async () => {
    await renderSidebar('/system-settings/site', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
    ])

    expect(await screen.findByText('Model Pricing: 1')).toBeInTheDocument()
    expect(screen.getByText('Billing & Payment: 1')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(2)
  })

  it('follows plugin changes and saved prices without a page reload', async () => {
    let issues = [issue('kling-v3', 'kling')]
    const { client } = await renderSidebar(
      '/dashboard/overview',
      ROLE.SUPER_ADMIN,
      () => issues
    )
    await screen.findByText('System Settings: 1')

    // A plugin action refreshes the count it may have changed.
    issues = [issue('kling-v3', 'kling'), issue('vidu-q3', 'vidu')]
    await act(() =>
      client.invalidateQueries({ queryKey: MODEL_PRICING_ISSUES_QUERY_KEY })
    )
    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()

    // Every pricing save runs this invalidation.
    issues = []
    await act(() => invalidateModelPricing(client))
    await waitFor(() => expect(badgedEntries()).toHaveLength(0))
  })

  it('never asks for the count below the super administrator role', async () => {
    const { get } = await renderSidebar(
      '/dashboard/overview',
      ROLE.ADMIN,
      () => [issue('kling-v3', 'kling')]
    )

    expect(
      await screen.findByRole('list', { name: 'Badged entries' })
    ).toBeInTheDocument()
    expect(get).not.toHaveBeenCalledWith('/api/option/model_pricing/issues')
    expect(badgedEntries()).toHaveLength(0)
  })
})
