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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import TraceQueryPage from '..'

type GetCall = { url: string; params?: Record<string, unknown> }
let calls: GetCall[] = []

function mockGet(handler: (call: GetCall) => unknown) {
  vi.spyOn(api, 'get').mockImplementation((async (
    url: string,
    config?: { params?: Record<string, unknown> }
  ) => {
    const call = { url, params: config?.params }
    calls.push(call)
    const result = handler(call)
    if (result instanceof Error) throw result
    return { data: result }
  }) as never)
}

const trace = (overrides: Record<string, unknown> = {}) => ({
  flow_id: 'flow-1',
  timestamp: '2026-11-06T00:00:00Z',
  duration: 1.5,
  status: 200,
  token_name: 'key-a',
  object_key: 'traces/key-a/2026-11/session-1.jsonl',
  request: { model: 'gpt-4o' },
  ...overrides,
})

beforeEach(() => {
  calls = []
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

// 这是本文件存在的首要理由。鉴权是内存里的 Authorization: Bearer <accessToken>
// （lib/auth-session 的 getCommonHeaders），不是 cookie。裸 fetch 一个头都不带，
// 而 /api/traces 走 middleware.UserAuth() —— 于是查询恒定 401。
// 迁移后这个页面从一开始就不可用，而渲染快照、typecheck、lint、build 全是绿的。
test('the query goes through the authenticated api client, not bare fetch', async () => {
  const bareFetch = vi.fn()
  vi.stubGlobal('fetch', bareFetch)
  mockGet(() => ({ traces: [trace()] }))

  render(<TraceQueryPage />)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))

  await waitFor(() => expect(calls).toHaveLength(1))
  expect(calls[0].url).toBe('/api/traces')
  expect(bareFetch).not.toHaveBeenCalled()
})

// 后端按参数「存在与否」决定过滤维度，空串会被当成「按空名称过滤」
// 而不是「不过滤」，查询结果恒为空。
test('blank filters are omitted instead of sent as empty strings', async () => {
  mockGet(() => ({ traces: [] }))

  render(<TraceQueryPage />)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))

  await waitFor(() => expect(calls).toHaveLength(1))
  expect(calls[0].params).toEqual({ limit: 100 })
})

test('filled filters are forwarded', async () => {
  mockGet(() => ({ traces: [] }))

  render(<TraceQueryPage />)
  await userEvent.type(screen.getByLabelText(/Token Name/), 'key-a')
  await userEvent.type(screen.getByLabelText(/Session ID/), 'sess-9')
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))

  await waitFor(() => expect(calls).toHaveLength(1))
  expect(calls[0].params).toMatchObject({
    token_name: 'key-a',
    session_id: 'sess-9',
    limit: 100,
  })
})

// 原先一律 throw new Error('Failed to fetch traces')，把「未鉴权」
// 「OSS 未配置」「列举超限」压成同一句，排障无从下手。
test('the server message surfaces instead of a generic failure line', async () => {
  mockGet(
    () =>
      Object.assign(new Error('Request failed'), {
        response: { status: 500, data: { message: 'OSS client not initialized' } },
      })
  )

  render(<TraceQueryPage />)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))

  expect(
    await screen.findByText(/OSS client not initialized/)
  ).toBeInTheDocument()
})

// 后端对「未配置轨迹存储」用 HTTP 200 + source=unconfigured 表达，
// 不是错误。此前 401 把这条路径完全挡住了，警示从未显示过。
test('an unconfigured backend renders its warning rather than an error', async () => {
  mockGet(() => ({
    traces: [],
    source: 'unconfigured',
    message: 'Trace storage is not configured',
  }))

  render(<TraceQueryPage />)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))

  expect(
    await screen.findByText(/Trace storage is not configured/)
  ).toBeInTheDocument()
  expect(screen.queryByText(/^Error:/)).not.toBeInTheDocument()
})

// window.open 是一次新的导航请求，带不上内存里的 Authorization 头，
// 后端 UserAuth 直接 401 —— 下载按钮点下去毫无反应。
test('downloading a trace file uses the api client, not window.open', async () => {
  const open = vi.fn()
  vi.stubGlobal('open', open)
  vi.stubGlobal('URL', {
    ...URL,
    createObjectURL: vi.fn(() => 'blob:stub'),
    revokeObjectURL: vi.fn(),
  })
  mockGet((call) =>
    call.url === '/api/traces'
      ? { traces: [trace()] }
      : new Blob(['{}'], { type: 'application/json' })
  )

  render(<TraceQueryPage />)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  const btn = await screen.findByRole('button', {
    name: 'Download raw trace file',
  })
  await userEvent.click(btn)

  await waitFor(() =>
    expect(calls.some((c) => c.url === '/api/traces/download')).toBe(true)
  )
  expect(
    calls.find((c) => c.url === '/api/traces/download')?.params
  ).toEqual({ file: 'traces/key-a/2026-11/session-1.jsonl' })
  expect(open).not.toHaveBeenCalled()
})

// 静默失败时按钮点下去毫无反应，使用者无法判断是权限、对象已过期还是
// OSS 没配。
test('a failed download reports the object key instead of failing silently', async () => {
  vi.stubGlobal('URL', {
    ...URL,
    createObjectURL: vi.fn(() => 'blob:stub'),
    revokeObjectURL: vi.fn(),
  })
  mockGet((call) =>
    call.url === '/api/traces'
      ? { traces: [trace()] }
      : new Error('forbidden')
  )

  render(<TraceQueryPage />)
  await userEvent.click(screen.getByRole('button', { name: 'Search' }))
  await userEvent.click(
    await screen.findByRole('button', { name: 'Download raw trace file' })
  )

  expect(await screen.findByRole('alert')).toHaveTextContent(
    /Download failed for traces\/key-a/
  )
})
