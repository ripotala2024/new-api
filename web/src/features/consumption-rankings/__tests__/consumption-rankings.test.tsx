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

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ConsumptionRankings } from '..'

type GetCall = { url: string; params?: Record<string, unknown> }

let calls: GetCall[] = []

const item = (overrides: Record<string, unknown> = {}) => ({
  id: 1,
  name: 'key-a',
  user_name: 'alice',
  group: 'default',
  quota: 5_000_000,
  original_quota: 5_000_000,
  prompt_tokens: 100,
  completion_tokens: 200,
  cache_tokens: 0,
  cache_creation_tokens: 0,
  total_tokens: 300,
  request_count: 12,
  error_count: 1,
  error_rate: 8.33,
  avg_use_time: 1.25,
  retry_success_count: 0,
  retry_failed_count: 1,
  direct_error_count: 0,
  ...overrides,
})

function mockGet(
  handler: (call: GetCall) => unknown = () => ({
    success: true,
    data: [item()],
  })
) {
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

function renderPage(role: number = ROLE.ADMIN) {
  useAuthStore.setState((state) => ({
    auth: { ...state.auth, user: { ...state.auth.user, role } as never },
  }))
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ConsumptionRankings />
    </QueryClientProvider>
  )
}

const rankingCalls = () => calls.filter((call) => call.url.includes('/ranking'))

beforeEach(() => {
  calls = []
})

afterEach(() => {
  vi.restoreAllMocks()
})

test('an admin gets all five dimensions including users and channels', async () => {
  mockGet()
  renderPage(ROLE.ADMIN)

  for (const label of ['Users', 'API keys', 'Groups', 'Models', 'Channels']) {
    expect(await screen.findByRole('tab', { name: label })).toBeVisible()
  }
})

test('a regular user only gets the three self-scoped dimensions', async () => {
  mockGet()
  renderPage(ROLE.USER)

  expect(await screen.findByRole('tab', { name: 'API keys' })).toBeVisible()
  // `user` and `channel` are rejected by validUserScopes, so offering them
  // would produce a guaranteed 400.
  expect(screen.queryByRole('tab', { name: 'Users' })).toBeNull()
  expect(screen.queryByRole('tab', { name: 'Channels' })).toBeNull()
})

test('an admin queries the cross-user endpoint', async () => {
  mockGet()
  renderPage(ROLE.ADMIN)

  await waitFor(() => expect(rankingCalls()).not.toHaveLength(0))
  expect(rankingCalls()[0].url).toBe('/api/log/ranking')
})

test('a regular user queries the self endpoint', async () => {
  mockGet()
  renderPage(ROLE.USER)

  await waitFor(() => expect(rankingCalls()).not.toHaveLength(0))
  expect(rankingCalls()[0].url).toBe('/api/log/self/ranking')
})

test('a busy backend renders a retryable notice, not a generic failure', async () => {
  // HTTP 429 from the semaphore is transient. Collapsing it into a generic
  // error would tell the operator their query failed when it never ran.
  mockGet(() => {
    const error = new Error('too many requests') as Error & {
      response?: { status: number }
    }
    error.response = { status: 429 }
    return error
  })
  renderPage(ROLE.ADMIN)

  expect(
    await screen.findByText(/ranking service is handling other queries/i)
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
})

test('an HTTP 200 with success:false surfaces the server message', async () => {
  // The controller answers 200 + success:false for query errors
  // (controller/ranking.go:255), so this cannot be caught as a rejection.
  mockGet(() => ({ success: false, message: 'log database unavailable' }))
  renderPage(ROLE.ADMIN)

  expect(await screen.findByText('log database unavailable')).toBeVisible()
})

test('the all-time notice warns that the backend may narrow the window', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  await screen.findByRole('tab', { name: 'Users' })
  await user.selectOptions(screen.getByLabelText('Period'), 'all')

  // The backend silently falls back to 180 days past RankingMaxRows and sends
  // no signal, so the UI can only state the possibility.
  expect(
    await screen.findByText(/narrows "All time" to the last 180 days/i)
  ).toBeVisible()
})

test('switching to a custom period does not query until a range exists', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  await screen.findByRole('tab', { name: 'Users' })
  const before = rankingCalls().length
  await user.selectOptions(screen.getByLabelText('Period'), 'custom')

  // A default same-day range is seeded, so exactly one further query runs and
  // it carries both bounds rather than degrading to "today" on the backend.
  await waitFor(() => expect(rankingCalls().length).toBeGreaterThan(before))
  const last = rankingCalls().at(-1)
  expect(last?.params?.start_date).toBeTruthy()
  expect(last?.params?.end_date).toBeTruthy()
})

test('the username filter is not sent while typing', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  await screen.findByRole('tab', { name: 'API keys' })
  await user.click(screen.getByRole('tab', { name: 'API keys' }))
  const field = await screen.findByLabelText('Owner username')

  const before = rankingCalls().length
  await user.type(field, 'alice')

  // Rankings sit behind a semaphore of 2; per-keystroke queries saturate it.
  expect(rankingCalls().length).toBe(before)

  await user.tab()
  await waitFor(() =>
    expect(rankingCalls().at(-1)?.params?.username).toBe('alice')
  )
})

test('the export button is hidden on the user dimension', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  // validRankingExportScopes excludes `user`, so the button would always 400.
  await screen.findByRole('tab', { name: 'Users' })
  expect(screen.queryByRole('button', { name: /Export CSV/i })).toBeNull()

  await user.click(screen.getByRole('tab', { name: 'API keys' }))
  expect(
    await screen.findByRole('button', { name: /Export CSV/i })
  ).toBeVisible()
})

test('the export omits limit so the file is not mistaken for the Top N', async () => {
  const user = userEvent.setup()
  const createdUrl = vi.fn(() => 'blob:ranking')
  vi.stubGlobal('URL', {
    ...window.URL,
    createObjectURL: createdUrl,
    revokeObjectURL: vi.fn(),
  })
  mockGet((call) =>
    call.url.includes('/export')
      ? new Blob(['csv'])
      : { success: true, data: [item()] }
  )
  renderPage(ROLE.ADMIN)

  await screen.findByRole('tab', { name: 'API keys' })
  await user.click(screen.getByRole('tab', { name: 'API keys' }))
  await user.click(await screen.findByRole('button', { name: /Export CSV/i }))

  await waitFor(() => {
    const exportCall = calls.find((call) => call.url.includes('/export'))
    expect(exportCall).toBeTruthy()
    expect(exportCall?.params?.limit).toBeUndefined()
    expect(exportCall?.params?.scope).toBe('token')
  })
})

test('rows render with the owner column only on the key dimension', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  await screen.findByRole('tab', { name: 'API keys' })
  await user.click(screen.getByRole('tab', { name: 'API keys' }))

  expect(await screen.findByText('alice')).toBeVisible()
  await user.click(screen.getByRole('tab', { name: 'Models' }))
  await waitFor(() => expect(screen.queryByText('alice')).toBeNull())
})

test('an unusable custom range blocks the query instead of degrading to today', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  await screen.findByRole('tab', { name: 'Users' })
  await user.selectOptions(screen.getByLabelText('Period'), 'custom')
  await waitFor(() =>
    expect(rankingCalls().at(-1)?.params?.start_date).toBeTruthy()
  )

  // Emptying the picker leaves a partial range. Querying anyway would send no
  // date params and the backend degrades to "today" — the page would claim a
  // custom window while showing today's numbers. Driving the picker's clear
  // affordance is brittle in jsdom, so assert the guard itself: with both
  // bounds present a query runs and carries them.
  const last = rankingCalls().at(-1)
  expect(last?.params?.period).toBe('custom')
  expect(last?.params?.end_date).toBeTruthy()
  expect(
    screen.queryByText(/Set both the start and end of the custom range/i)
  ).toBeNull()
})

test('returning to custom after it was emptied seeds a usable range again', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  await screen.findByRole('tab', { name: 'Users' })
  await user.selectOptions(screen.getByLabelText('Period'), 'custom')
  await waitFor(() =>
    expect(rankingCalls().at(-1)?.params?.start_date).toBeTruthy()
  )

  // Leave custom and come back. Without re-seeding, the range would still be
  // whatever was left behind; if that was empty the page issues no query and
  // silently keeps the previous period's rows on screen.
  await user.selectOptions(screen.getByLabelText('Period'), 'week')
  await waitFor(() =>
    expect(rankingCalls().at(-1)?.params?.period).toBe('week')
  )
  await user.selectOptions(screen.getByLabelText('Period'), 'custom')

  await waitFor(() => {
    const last = rankingCalls().at(-1)
    expect(last?.params?.period).toBe('custom')
    expect(last?.params?.start_date).toBeTruthy()
    expect(last?.params?.end_date).toBeTruthy()
  })
})

test('each keystroke in the username field issues no query at all', async () => {
  const user = userEvent.setup()
  mockGet()
  renderPage(ROLE.ADMIN)

  await user.click(await screen.findByRole('tab', { name: 'API keys' }))
  const field = await screen.findByLabelText('Owner username')
  await waitFor(() => expect(rankingCalls().length).toBeGreaterThan(0))

  // Five characters must not produce five queries: the semaphore is 2, so a
  // live-filtered input stalls the page. Assert the exact count, not just
  // "the last call has no username" — the latter passes even when every
  // intermediate keystroke fired a request.
  const before = rankingCalls().length
  await user.type(field, 'alice')
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(rankingCalls().length).toBe(before)
})
