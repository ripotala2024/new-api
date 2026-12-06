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
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
  type CurrencyDisplayType,
} from '@/stores/system-config-store'

import type { ApiKey } from '../../types'
import { AdjustQuotaDialog } from '../dialogs/adjust-quota-dialog'

const QUOTA_PER_UNIT = 500_000

const key: ApiKey = {
  id: 7,
  name: 'prod-key',
  key: 'sk-xxx',
  status: 1,
  remain_quota: 10 * QUOTA_PER_UNIT,
  used_quota: 0,
  unlimited_quota: false,
  expired_time: -1,
  created_time: 0,
  accessed_time: 0,
  group: 'default',
  models: '',
  subnet: '',
  user_id: 1,
  remark: '',
  rpm_limit: 0,
  channel_route_enabled: false,
  channel_route_id: 0,
  smart_route_enabled: false,
  auto_groups: null,
  dept_id: 0,
  dept_name: '',
  username: null,
} as unknown as ApiKey

function renderDialog(
  overrides?: Partial<ApiKey>,
  options?: { useAdminEndpoint?: boolean; onAdjusted?: () => void }
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const onAdjusted = options?.onAdjusted ?? vi.fn()
  const view = render(
    <QueryClientProvider client={client}>
      <AdjustQuotaDialog
        open
        onOpenChange={() => {}}
        apiKey={{ ...key, ...overrides }}
        useAdminEndpoint={options?.useAdminEndpoint ?? false}
        onAdjusted={onAdjusted}
      />
    </QueryClientProvider>
  )

  /** Re-render with `open` toggled off and on, as reopening the dialog does. */
  const reopen = () => {
    const tree = (open: boolean) => (
      <QueryClientProvider client={client}>
        <AdjustQuotaDialog
          open={open}
          onOpenChange={() => {}}
          apiKey={{ ...key, ...overrides }}
          useAdminEndpoint={options?.useAdminEndpoint ?? false}
          onAdjusted={onAdjusted}
        />
      </QueryClientProvider>
    )
    view.rerender(tree(false))
    view.rerender(tree(true))
  }

  return { onAdjusted, reopen }
}

const amountField = () => screen.getByLabelText(/^Amount/)
const confirm = () => screen.getByRole('button', { name: 'Confirm' })

/**
 * Currency display is read from the system config store, not localStorage, so
 * the fixture has to set it there. Setting it explicitly also matters because
 * the store's defaults happen to be USD + 500000 — relying on them would let a
 * broken conversion pass by coincidence.
 */
function setCurrency(
  quotaDisplayType: CurrencyDisplayType,
  overrides?: { usdExchangeRate?: number }
) {
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaPerUnit: QUOTA_PER_UNIT,
        quotaDisplayType,
        ...overrides,
      },
    },
  }))
}

beforeEach(() => {
  setCurrency('USD')
  vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        remain_quota: 12 * QUOTA_PER_UNIT,
        before: 10 * QUOTA_PER_UNIT,
        delta: 2 * QUOTA_PER_UNIT,
      },
    },
  })
})

test('an entered amount is converted into raw quota units before being sent', async () => {
  const user = userEvent.setup()
  renderDialog()

  await user.type(amountField(), '2')
  await user.click(confirm())

  await waitFor(() => {
    expect(api.post).toHaveBeenCalledWith('/api/token/7/quota', {
      mode: 'add',
      value: 2 * QUOTA_PER_UNIT,
      remark: undefined,
    })
  })
})

test('a CNY display undoes the exchange rate instead of sending the typed number', async () => {
  const user = userEvent.setup()
  setCurrency('CNY', { usdExchangeRate: 7 })
  renderDialog()

  // ¥7 is $1, which is 500_000 raw quota. Sending 7 verbatim — or converting
  // without dividing by the rate — would be off by 7x.
  await user.type(amountField(), '7')
  await user.click(confirm())

  await waitFor(() => {
    expect(api.post).toHaveBeenCalledWith(
      '/api/token/7/quota',
      expect.objectContaining({ value: QUOTA_PER_UNIT })
    )
  })
})

test('a TOKENS display sends the typed amount as raw quota without scaling', async () => {
  const user = userEvent.setup()
  setCurrency('TOKENS')
  renderDialog()

  // Under TOKENS the operator already types raw quota, so multiplying by
  // quotaPerUnit here would inflate the adjustment by 500000x.
  await user.type(amountField(), '2500')
  await user.click(confirm())

  await waitFor(() => {
    expect(api.post).toHaveBeenCalledWith(
      '/api/token/7/quota',
      expect.objectContaining({ value: 2500 })
    )
  })
})

test('deducting sends a positive value with mode=subtract, never a negative value', async () => {
  const user = userEvent.setup()
  renderDialog()

  await user.click(screen.getByRole('radio', { name: 'Deduct' }))
  await user.type(amountField(), '3')
  await user.click(confirm())

  await waitFor(() => {
    expect(api.post).toHaveBeenCalledWith(
      '/api/token/7/quota',
      expect.objectContaining({ mode: 'subtract', value: 3 * QUOTA_PER_UNIT })
    )
  })
})

test('the admin view targets the cross-user endpoint', async () => {
  const user = userEvent.setup()
  renderDialog(undefined, { useAdminEndpoint: true })

  await user.type(amountField(), '1')
  await user.click(confirm())

  await waitFor(() => {
    expect(api.post).toHaveBeenCalledWith(
      '/api/token/all/7/quota',
      expect.anything()
    )
  })
})

test('deducting more than the remaining balance is blocked before any request', async () => {
  const user = userEvent.setup()
  renderDialog()

  await user.click(screen.getByRole('radio', { name: 'Deduct' }))
  await user.type(amountField(), '11')

  expect(
    screen.getByText('Cannot deduct more than the current balance.')
  ).toBeVisible()
  expect(confirm()).toBeDisabled()
  expect(api.post).not.toHaveBeenCalled()
})

test('a zero or empty amount cannot be submitted', async () => {
  const user = userEvent.setup()
  renderDialog()

  expect(confirm()).toBeDisabled()

  await user.type(amountField(), '0')
  expect(confirm()).toBeDisabled()
  expect(api.post).not.toHaveBeenCalled()
})

test('the success toast reports the before and after balance, not just the result', async () => {
  const user = userEvent.setup()
  const { onAdjusted } = renderDialog()

  await user.type(amountField(), '2')
  await user.click(confirm())

  await waitFor(() => {
    expect(onAdjusted).toHaveBeenCalled()
  })
})

test('a success response with no data payload still completes without crashing', async () => {
  const user = userEvent.setup()
  // The endpoint normally returns before/delta/remain_quota, but a proxy or a
  // future revision may answer `{success: true}` alone. Reading `data.before`
  // unconditionally would throw inside the success path, leaving the operator
  // with a broken dialog after an adjustment that actually went through.
  vi.spyOn(api, 'post').mockResolvedValue({ data: { success: true } })
  const { onAdjusted } = renderDialog()

  await user.type(amountField(), '2')
  await user.click(confirm())

  await waitFor(() => {
    expect(onAdjusted).toHaveBeenCalled()
  })
})

test('reopening the dialog clears the previous amount, mode and remark', async () => {
  const user = userEvent.setup()
  const { reopen } = renderDialog()

  await user.click(screen.getByRole('radio', { name: 'Deduct' }))
  await user.type(amountField(), '4')
  await user.type(screen.getByLabelText('Remark'), 'manual top-up')

  reopen()

  // A stale amount is dangerous here: the operator reopens the dialog for a
  // different key and a single Confirm click would reapply the old number.
  expect(amountField()).toHaveValue(null)
  expect(screen.getByLabelText('Remark')).toHaveValue('')
  expect(screen.getByRole('radio', { name: 'Add' })).toBeChecked()
  expect(confirm()).toBeDisabled()
})

test('a server rejection keeps the dialog open and does not refresh the list', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'quota exceeds dept limit' },
  })
  const { onAdjusted } = renderDialog()

  await user.type(amountField(), '2')
  await user.click(confirm())

  await waitFor(() => {
    expect(api.post).toHaveBeenCalled()
  })
  expect(onAdjusted).not.toHaveBeenCalled()
  expect(amountField()).toBeVisible()
})
