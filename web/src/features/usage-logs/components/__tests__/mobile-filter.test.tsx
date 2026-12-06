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
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import {
  render,
  screen,
  waitFor,
  within,
  fireEvent,
  cleanup,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import zhTW from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { CommonLogsFilterBar } from '../common-logs-filter-bar'
import { CompactDateTimeRangePicker } from '../compact-date-time-range-picker'
import { LogsFilterToolbar } from '../logs-filter-toolbar'
import { UsageLogsProvider } from '../usage-logs-provider'

const captureDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'setPointerCapture'
)
const statsPreferenceKey = 'usage-logs-stats-opt-in-v2'
const oldStatsPreferenceKey = 'usage-logs-stats-visible'
let previousStatsPreference: string | null
let previousOldStatsPreference: string | null

beforeEach(() => {
  previousStatsPreference = localStorage.getItem(statsPreferenceKey)
  previousOldStatsPreference = localStorage.getItem(oldStatsPreferenceKey)
  localStorage.removeItem(statsPreferenceKey)
  localStorage.removeItem(oldStatsPreferenceKey)
  Object.defineProperty(HTMLElement.prototype, 'setPointerCapture', {
    configurable: true,
    value: vi.fn(),
  })
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
})

function Fixture() {
  const table = useReactTable({
    data: [],
    columns: [],
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <UsageLogsProvider>
      <CommonLogsFilterBar table={table} />
    </UsageLogsProvider>
  )
}
async function renderMobileFilter() {
  const original = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...original(query),
    matches: query === '(max-width: 640px)',
  }))
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url === '/api/user/self/groups' ? {} : { quota: 0, rpm: 0, tpm: 0 },
    },
  }))
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const logs = createRoute({
    getParentRoute: () => auth,
    path: '/usage-logs/$section',
    component: Fixture,
    validateSearch: (search: Record<string, unknown>) => search,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([logs])]),
    history: createMemoryHistory({
      initialEntries: [
        '/usage-logs/common?page=3&type=%5B%222%22%5D&group=default',
      ],
    }),
  })
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('button', { name: 'Filter' })
  return router
}
afterEach(async () => {
  if (captureDescriptor) {
    Object.defineProperty(
      HTMLElement.prototype,
      'setPointerCapture',
      captureDescriptor
    )
  } else Reflect.deleteProperty(HTMLElement.prototype, 'setPointerCapture')
  cleanup()
  for (const [key, value] of [
    [statsPreferenceKey, previousStatsPreference],
    [oldStatsPreferenceKey, previousOldStatsPreference],
  ] as const) {
    if (value === null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  }
  vi.restoreAllMocks()
  vi.useRealTimers()
  await i18next.changeLanguage('en')
})

it('applies the selected mobile date range directly and resets pagination while retaining filters', async () => {
  const router = await renderMobileFilter()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: /^\d{4}-\d{2}/ }))
  fireEvent.change(screen.getByLabelText('Start Time'), {
    target: { value: '2026-09-07T09:30' },
  })
  fireEvent.change(screen.getByLabelText('End Time'), {
    target: { value: '2026-09-08T17:45' },
  })
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({
      page: 1,
      group: 'default',
      type: ['2'],
      startTime: new Date('2026-09-07T09:30').getTime(),
      endTime: new Date('2026-09-08T17:45').getTime(),
    })
  )
})

it('applies mobile drawer filters only when Search is pressed', async () => {
  const router = await renderMobileFilter()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Filter' }))
  const dialog = await screen.findByRole('dialog', { name: 'Filter' })
  await user.type(
    within(dialog).getByPlaceholderText('Model Name'),
    'gemini-3.7-flash'
  )
  expect(router.state.location.search).not.toHaveProperty('model')
  await user.click(within(dialog).getByRole('button', { name: 'Search' }))
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({
      page: 1,
      model: 'gemini-3.7-flash',
    })
  )
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Filter' })
    ).not.toBeInTheDocument()
  )
})

it('keeps all quick actions visible without opening a menu', async () => {
  await renderMobileFilter()
  const user = userEvent.setup()
  for (const name of ['Hide', 'Filter', 'Search', 'Export', 'View']) {
    expect(screen.getByRole('button', { name })).toBeVisible()
  }
  expect(screen.queryByRole('button', { name: 'More' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Hide' }))
  expect(screen.getByRole('button', { name: 'Show' })).toBeVisible()
  screen.getByRole('button', { name: 'Show' }).focus()
  for (const name of ['Filter', 'Search', 'Export', 'View']) {
    await user.tab()
    expect(screen.getByRole('button', { name })).toHaveFocus()
  }
})

function LoadingFixture(props: { loading: boolean; onSearch: () => void }) {
  const table = useReactTable({
    data: [],
    columns: [],
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <LogsFilterToolbar
      table={table}
      compactMobile
      mobilePinnedFilters={<span>Date Range</span>}
      primaryFilters={null}
      hasActiveFilters={false}
      onReset={() => {}}
      onSearch={props.onSearch}
      searchLoading={props.loading}
    />
  )
}

it('keeps Search visible while loading and prevents repeated searches', async () => {
  const original = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...original(query),
    matches: query === '(max-width: 640px)',
  }))
  const onSearch = vi.fn()
  const user = userEvent.setup()
  const view = render(<LoadingFixture loading onSearch={onSearch} />)
  const search = screen.getByRole('button', { name: 'Search' })
  expect(search).toBeVisible()
  expect(search).toBeDisabled()
  expect(search).toHaveAttribute('aria-busy', 'true')
  await user.click(search)
  expect(onSearch).not.toHaveBeenCalled()
  view.rerender(<LoadingFixture loading={false} onSearch={onSearch} />)
  expect(search).toBeEnabled()
  await user.click(search)
  expect(onSearch).toHaveBeenCalledTimes(1)
})

it('places the end action between Search and View on desktop', () => {
  function DesktopFixture() {
    const table = useReactTable({
      data: [],
      columns: [],
      getCoreRowModel: getCoreRowModel(),
    })
    return (
      <LogsFilterToolbar
        table={table}
        primaryFilters={null}
        actionEnd={<button type='button'>Export</button>}
        hasActiveFilters={false}
        onReset={() => {}}
        onSearch={() => {}}
      />
    )
  }
  render(<DesktopFixture />)
  const names = screen
    .getAllByRole('button')
    .map((button) => button.textContent)
  expect(names.slice(-4)).toEqual(['Reset', 'Search', 'Export', 'View'])
})

it('does not invalidate hidden statistics when applying log filters', async () => {
  const invalidate = vi.spyOn(QueryClient.prototype, 'invalidateQueries')
  await renderMobileFilter()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Search' }))
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['logs'] })
  expect(invalidate).not.toHaveBeenCalledWith({
    queryKey: ['usage-logs-stats'],
  })
  await user.click(screen.getByRole('button', { name: 'Show Statistics' }))
  expect(await screen.findByText('Usage')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Search' }))
  expect(invalidate).toHaveBeenCalledWith({
    queryKey: ['usage-logs-stats'],
  })
})

it('collapses only date and statistics while keeping the right-hand quick actions visible', async () => {
  // The old private UI wrote true even though stats were hard-disabled.
  localStorage.setItem(oldStatsPreferenceKey, 'true')
  await renderMobileFilter()
  const user = userEvent.setup()
  const statCalls = () =>
    vi.mocked(api.get).mock.calls.filter(([url]) =>
      /^\/api\/log(?:\/self)?\/stat\?/.test(String(url))
    )
  expect(screen.queryByText('Usage')).not.toBeInTheDocument()
  expect(statCalls()).toHaveLength(0)
  await user.click(screen.getByRole('button', { name: 'Show Statistics' }))
  expect(await screen.findByText('Usage')).toBeVisible()
  expect(statCalls().length).toBeGreaterThan(0)
  expect(localStorage.getItem(statsPreferenceKey)).toBe('true')
  const date =
    screen
      .getByRole('button', { name: /^\d{4}-\d{2}/ })
      .getAttribute('aria-label') ?? ''
  expect(await screen.findByText('Usage')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Collapse' }))
  expect(screen.getByRole('button', { name: 'Expand' })).toHaveAttribute(
    'aria-expanded',
    'false'
  )
  expect(screen.queryByRole('button', { name: date })).not.toBeInTheDocument()
  expect(screen.queryByText('Usage')).not.toBeInTheDocument()
  const actions = screen.getByRole('group', { name: 'Actions' })
  for (const name of ['Hide', 'Filter', 'Search', 'Export', 'View']) {
    expect(within(actions).getByRole('button', { name })).toBeVisible()
  }
  expect(
    within(actions).queryByRole('button', { name: 'Expand' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Expand' }))
  expect(screen.getByRole('button', { name: 'Collapse' })).toHaveAttribute(
    'aria-expanded',
    'true'
  )
  expect(screen.getByRole('button', { name: date })).toBeVisible()
  expect(await screen.findByText('Usage')).toBeVisible()
})

it.each([
  { language: 'zh', resources: zh.translation },
  { language: 'zh-TW', resources: zhTW.translation },
])(
  'labels the calendar-month preset as 本月 in $language and selects the complete month',
  async ({ language, resources }) => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 8, 8, 12))
    i18next.addResourceBundle(language, 'translation', resources, true, true)
    await i18next.changeLanguage(language)
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(
      <CompactDateTimeRangePicker
        start={new Date(2026, 7, 10)}
        end={new Date(2026, 8, 8)}
        onChange={onChange}
      />
    )
    await user.click(screen.getByRole('button', { name: /^2026/ }))
    const preset = screen.getByRole('button', { name: '本月' })
    expect(preset).toBeVisible()
    await user.click(preset)
    expect(onChange).toHaveBeenCalledWith({
      start: new Date(2026, 8, 1),
      end: new Date(2026, 8, 30, 23, 59, 59, 999),
      rangePreset: 'month',
    })
  }
)

it('keeps the seconds of the current range when it is confirmed again', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(
    <CompactDateTimeRangePicker
      start={new Date(2026, 8, 7, 9, 30, 15)}
      end={new Date(2026, 8, 8, 17, 45, 59)}
      onChange={onChange}
    />
  )
  await user.click(screen.getByRole('button', { name: /^2026/ }))
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(onChange).toHaveBeenCalledWith({
    start: new Date(2026, 8, 7, 9, 30, 15),
    end: new Date(2026, 8, 8, 17, 45, 59),
  })
})

it('shows the seconds of the selected range on the trigger', () => {
  render(
    <CompactDateTimeRangePicker
      start={new Date(2026, 8, 7, 9, 30, 15)}
      end={new Date(2026, 8, 8, 17, 45, 59)}
      onChange={() => undefined}
    />
  )
  expect(
    screen.getByRole('button', {
      name: '2026-09-07 09:30:15 ~ 2026-09-08 17:45:59',
    })
  ).toBeVisible()
})

it.each([
  { label: '5 minutes', minutes: 5, rangePreset: '5m' },
  { label: '30 minutes', minutes: 30, rangePreset: '30m' },
  { label: '1 hour', minutes: 60, rangePreset: '1h' },
  { label: '3 hours', minutes: 180, rangePreset: '3h' },
  { label: '12 hours', minutes: 720, rangePreset: '12h' },
  { label: '24 Hours', minutes: 1440, rangePreset: '24h' },
  { label: '2 Days', minutes: 2880, rangePreset: '2d' },
  { label: '7 Days', minutes: 7 * 1440, rangePreset: '7d' },
  { label: '30 Days', minutes: 30 * 1440, rangePreset: '30d' },
])('selects a rolling $label log range', async ({ label, minutes, rangePreset }) => {
  vi.useFakeTimers({ toFake: ['Date'] })
  const now = new Date(2026, 8, 8, 12, 34, 56)
  vi.setSystemTime(now)
  const user = userEvent.setup()
  const onChange = vi.fn()
  render(
    <CompactDateTimeRangePicker
      start={new Date(2026, 8, 8, 11)}
      end={now}
      onChange={onChange}
    />
  )
  await user.click(screen.getByRole('button', { name: /^2026/ }))
  await user.click(screen.getByRole('button', { name: label }))
  expect(onChange).toHaveBeenCalledWith({
    start: new Date(now.getTime() - minutes * 60_000),
    end: now,
    rangePreset,
  })
})
