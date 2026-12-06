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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PerformanceSection } from '../performance-section'

const OPTION_KEY = 'performance_setting.upstream_bind_client_context'

const SWITCH_NAME = 'Bind upstream requests to client context'

const baseDefaults = {
  'performance_setting.disk_cache_enabled': false,
  'performance_setting.disk_cache_threshold_mb': 10,
  'performance_setting.disk_cache_max_size_mb': 1024,
  'performance_setting.disk_cache_path': '',
  'performance_setting.monitor_enabled': false,
  'performance_setting.monitor_cpu_threshold': 90,
  'performance_setting.monitor_memory_threshold': 90,
  'performance_setting.monitor_disk_threshold': 95,
  'performance_setting.upstream_bind_client_context': false,
}

/**
 * `omitKey` models an existing deployment whose `option` table has no row for
 * this key yet — the realistic state right after an upgrade. The section must
 * fall back to `false` there, because `true` silently changes relay behaviour
 * (client disconnects start cancelling upstream requests) on a deployment
 * whose operator never asked for it.
 */
function Fixture(props: { bindClientContext?: boolean; omitKey?: boolean }) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  const defaults = { ...baseDefaults }
  if (props.omitKey) {
    delete (defaults as Record<string, unknown>)[OPTION_KEY]
  } else {
    defaults[OPTION_KEY] = props.bindClientContext ?? false
  }
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <PerformanceSection defaultValues={defaults} />
      </SettingsPageProvider>
    </>
  )
}

async function renderSection(
  bindClientContext?: boolean,
  options?: { omitKey?: boolean }
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <Fixture
        bindClientContext={bindClientContext}
        omitKey={options?.omitKey}
      />
    </QueryClientProvider>
  )
  return screen.findByRole('switch', { name: SWITCH_NAME })
}

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: null },
  })
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
})

test('the switch reflects the persisted value instead of defaulting to on', async () => {
  const off = await renderSection(false)
  expect(off).toHaveAttribute('aria-checked', 'false')
})

test('an already-enabled deployment renders the switch as on', async () => {
  const on = await renderSection(true)
  expect(on).toHaveAttribute('aria-checked', 'true')
})

test('a deployment that never stored the key falls back to off, not on', async () => {
  const missing = await renderSection(undefined, { omitKey: true })
  expect(missing).toHaveAttribute('aria-checked', 'false')
  expect(
    screen.getByText(/the upstream request uses an independent context/i)
  ).toBeVisible()
})

test('the description states the behavioural consequence for each state', async () => {
  const user = userEvent.setup()
  const toggle = await renderSection(false)

  // Off is the safe fallback: the operator must be able to tell that upstream
  // requests survive a client disconnect before deciding to flip this.
  expect(
    screen.getByText(/the upstream request uses an independent context/i)
  ).toBeVisible()

  await user.click(toggle)

  expect(
    screen.getByText(/the upstream request is cancelled as well/i)
  ).toBeVisible()
})

test('saving an enabled switch persists the option key with a boolean true', async () => {
  const user = userEvent.setup()
  const toggle = await renderSection(false)

  await user.click(toggle)
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))

  await waitFor(() => {
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/',
      expect.objectContaining({ key: OPTION_KEY, value: true })
    )
  })
})

test('turning the switch back off persists false rather than dropping the key', async () => {
  const user = userEvent.setup()
  const toggle = await renderSection(true)

  await user.click(toggle)
  await user.click(screen.getByRole('button', { name: 'Save Changes' }))

  await waitFor(() => {
    expect(api.put).toHaveBeenCalledWith(
      '/api/option/',
      expect.objectContaining({ key: OPTION_KEY, value: false })
    )
  })
})

test('an untouched switch is not sent on save', async () => {
  const user = userEvent.setup()
  await renderSection(true)

  await user.click(screen.getByRole('button', { name: 'Save Changes' }))

  await waitFor(() => {
    expect(
      vi
        .mocked(api.put)
        .mock.calls.filter(([, body]) =>
          Boolean(
            body &&
            typeof body === 'object' &&
            (body as { key?: string }).key === OPTION_KEY
          )
        )
    ).toHaveLength(0)
  })
})
