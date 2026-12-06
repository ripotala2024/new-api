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
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { FrtMigrationSection } from '../frt-migration-section'

const WEEKS_URL = '/api/admin/migration/frt-weeks'
const STATUS_URL = '/api/admin/migration/frt-weeks/status'
const POLL_INTERVAL_MS = 2000

type WeekFixture = {
  weekNo: number
  weekStart: string
  weekEnd: string
  recordCount: number
  status: string
}

const week = (overrides: Partial<WeekFixture> = {}): WeekFixture => ({
  weekNo: 1,
  weekStart: '2025-01-06',
  weekEnd: '2025-01-12',
  recordCount: 1234,
  status: 'pending',
  ...overrides,
})

/**
 * The status endpoint answers with its payload at the top level, so these
 * fixtures deliberately do NOT nest under `data`.
 */
function mockApi(options: {
  weeks?: { success: boolean; message?: string; data?: WeekFixture[] }
  status?: {
    success: boolean
    runningWeekNo: number
    status: string
    progress: number
  }
}) {
  const weeks = options.weeks ?? { success: true, data: [week()] }
  const status = options.status ?? {
    success: true,
    runningWeekNo: -1,
    status: '',
    progress: 0,
  }

  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === WEEKS_URL) return { data: weeks }
    if (url === STATUS_URL) return { data: status }
    throw new Error(`unexpected GET ${url}`)
  })
  return { get }
}

function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <FrtMigrationSection />
    </QueryClientProvider>
  )
}

function rowFor(weekNo: number) {
  const cell = screen.getByText(`Week ${weekNo}`)
  const row = cell.closest('tr')
  if (!row) throw new Error(`no row for week ${weekNo}`)
  return row
}

test('each week row shows its range, record count and status', async () => {
  mockApi({
    weeks: {
      success: true,
      data: [
        week({ weekNo: 1, status: 'completed' }),
        week({ weekNo: 2, status: 'partial', recordCount: 500 }),
        week({ weekNo: 3, status: 'no_data', recordCount: 0 }),
        week({ weekNo: 4, status: 'pending' }),
      ],
    },
  })
  renderSection()

  const first = await waitFor(() => rowFor(1))
  expect(within(first).getByText('2025-01-06 ~ 2025-01-12')).toBeVisible()
  // The count is locale-formatted, not raw.
  expect(within(first).getByText('1,234 rows')).toBeVisible()
  expect(within(first).getByText('Completed')).toBeVisible()

  expect(within(rowFor(2)).getByText('Partially completed')).toBeVisible()
  expect(within(rowFor(3)).getByText('No data')).toBeVisible()
  expect(within(rowFor(4)).getByText('Not started')).toBeVisible()
})

test('completion rate counts only completed weeks', async () => {
  mockApi({
    weeks: {
      success: true,
      data: [
        week({ weekNo: 1, status: 'completed' }),
        week({ weekNo: 2, status: 'partial' }),
        week({ weekNo: 3, status: 'completed' }),
        week({ weekNo: 4, status: 'no_data' }),
      ],
    },
  })
  renderSection()

  expect(await screen.findByText('2 of 4 weeks')).toBeVisible()
})

test('completed and no-data weeks cannot be migrated, pending ones can', async () => {
  mockApi({
    weeks: {
      success: true,
      data: [
        week({ weekNo: 1, status: 'completed' }),
        week({ weekNo: 2, status: 'no_data' }),
        week({ weekNo: 3, status: 'partial' }),
        week({ weekNo: 4, status: 'pending' }),
      ],
    },
  })
  renderSection()

  await waitFor(() => rowFor(1))
  expect(within(rowFor(1)).getByRole('button')).toBeDisabled()
  expect(within(rowFor(2)).getByRole('button')).toBeDisabled()
  // A partial week is resumable: its columns are only half filled.
  expect(within(rowFor(3)).getByRole('button')).toBeEnabled()
  expect(within(rowFor(4)).getByRole('button')).toBeEnabled()
})

test('an unsupported log database shows the reason instead of an empty table', async () => {
  // Both endpoints answer HTTP 200 with success:false here, so the reason only
  // reaches the operator if it is rendered rather than thrown away.
  mockApi({
    weeks: {
      success: false,
      message: 'FRT 分周迁移仅支持 PostgreSQL 日志库',
    },
  })
  renderSection()

  expect(
    await screen.findByText('FRT 分周迁移仅支持 PostgreSQL 日志库')
  ).toBeVisible()
  expect(screen.getByText('No weeks need migrating.')).toBeVisible()
})

test('the week the server reports as running shows its live progress', async () => {
  mockApi({
    weeks: { success: true, data: [week({ weekNo: 1 }), week({ weekNo: 2 })] },
    status: {
      success: true,
      runningWeekNo: 2,
      status: 'backfilling',
      progress: 60,
    },
  })
  renderSection()

  // Status is fetched on mount, so another admin's in-flight migration is
  // visible without this tab having started it.
  expect(await screen.findByText('Running 60%')).toBeVisible()
  expect(within(rowFor(2)).getByRole('button', { name: /Running/ })).toBeTruthy()
  // Nothing else may start while a week holds the server-side lock.
  expect(within(rowFor(1)).getByRole('button')).toBeDisabled()
})

test('a failed migration is surfaced while the server still reports the week', async () => {
  mockApi({
    weeks: { success: true, data: [week({ weekNo: 1 })] },
    status: {
      success: true,
      runningWeekNo: 1,
      status: 'failed',
      progress: 40,
    },
  })
  renderSection()

  expect(await screen.findByText('Migration failed')).toBeVisible()
})

test('starting a week posts to that week and reflects it as running', async () => {
  mockApi({ weeks: { success: true, data: [week({ weekNo: 3 })] } })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, message: 'started' } })
  const user = userEvent.setup()
  renderSection()

  await waitFor(() => rowFor(3))
  await user.click(within(rowFor(3)).getByRole('button'))

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/admin/migration/frt-weeks/3/execute'
    )
  )
  // The status cache is seeded from the server's committed assignment, so the
  // row flips to running without waiting for the first poll.
  expect(await screen.findByText('Running 0%')).toBeVisible()
})

test('when the server goes idle again the week list is re-read', async () => {
  let weekStatus = 'pending'
  let statusPayload = {
    success: true,
    runningWeekNo: -1,
    status: '',
    progress: 0,
  }
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === WEEKS_URL) {
      return {
        data: { success: true, data: [week({ weekNo: 1, status: weekStatus })] },
      }
    }
    if (url === STATUS_URL) return { data: statusPayload }
    throw new Error(`unexpected GET ${url}`)
  })
  vi.spyOn(api, 'post').mockImplementation(async () => {
    // The server finishes between the POST and the first poll; the week is
    // already migrated by the time the status says idle.
    weekStatus = 'completed'
    return { data: { success: true } }
  })
  const user = userEvent.setup()
  renderSection()

  await waitFor(() => rowFor(1))
  await user.click(within(rowFor(1)).getByRole('button'))
  expect(await screen.findByText('Running 0%')).toBeVisible()

  statusPayload = {
    success: true,
    runningWeekNo: -1,
    status: 'completed',
    progress: 100,
  }

  // Only the refetch triggered by the idle hand-off can turn this row green.
  expect(await screen.findByText('Completed')).toBeVisible()
  expect(await screen.findByText('1 of 1 weeks')).toBeVisible()
})

test('a rejected start does not leave the row stuck as running', async () => {
  mockApi({ weeks: { success: true, data: [week({ weekNo: 1 })] } })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'FRT 物化列迁移仅支持 PostgreSQL 日志库' },
  })
  const user = userEvent.setup()
  renderSection()

  await waitFor(() => rowFor(1))
  await user.click(within(rowFor(1)).getByRole('button'))

  await waitFor(() =>
    expect(within(rowFor(1)).getByRole('button')).toBeEnabled()
  )
  expect(screen.queryByText(/^Running/)).not.toBeInTheDocument()
})

test('an idle page does not keep polling the status endpoint', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout'] })
  try {
    const { get } = mockApi({
      weeks: { success: true, data: [week({ weekNo: 1 })] },
    })
    renderSection()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    const idleCalls = get.mock.calls.filter((c) => c[0] === STATUS_URL).length

    await act(async () => {
      await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS * 5)
    })

    // Nothing is running, so the one mount fetch must be the only one.
    expect(get.mock.calls.filter((c) => c[0] === STATUS_URL)).toHaveLength(
      idleCalls
    )
  } finally {
    vi.useRealTimers()
  }
})

test('a failing status endpoint does not turn into an endless poll', async () => {
  // The query never holds data in this case. Deciding "is it running?" from an
  // optional-chained read would compare undefined against the idle sentinel,
  // call that running, and retry every 2s for as long as the tab is open.
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout'] })
  try {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
      if (url === WEEKS_URL) {
        return { data: { success: true, data: [week({ weekNo: 1 })] } }
      }
      throw new Error('status endpoint unavailable')
    })
    renderSection()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    const settled = get.mock.calls.filter((c) => c[0] === STATUS_URL).length

    await act(async () => {
      await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS * 5)
    })

    expect(get.mock.calls.filter((c) => c[0] === STATUS_URL)).toHaveLength(
      settled
    )
  } finally {
    vi.useRealTimers()
  }
})

test('a rejected start re-enables the button even if the status endpoint is down', async () => {
  // With no status payload the completion effect cannot run, so the button is
  // only recoverable if the rejection path resets the pending week itself.
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    if (url === WEEKS_URL) {
      return { data: { success: true, data: [week({ weekNo: 1 })] } }
    }
    throw new Error('status endpoint unavailable')
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'rejected' },
  })
  const user = userEvent.setup()
  renderSection()

  await waitFor(() => rowFor(1))
  await user.click(within(rowFor(1)).getByRole('button'))

  await waitFor(() =>
    expect(within(rowFor(1)).getByRole('button')).toBeEnabled()
  )
})
