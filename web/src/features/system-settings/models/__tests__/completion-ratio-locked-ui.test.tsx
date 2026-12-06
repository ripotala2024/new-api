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
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import type { CompletionRatioInfo } from '../completion-ratio-meta'
import type { ModelRatioData } from '../model-pricing-core'
import { ModelPricingEditorPanel } from '../model-pricing-sheet'

const editData = {
  name: 'gpt-4o-2024-05-13',
  ratio: '1.5',
  completionRatio: '3',
  cacheRatio: '',
  createCacheRatio: '',
  imageRatio: '',
  audioRatio: '',
  audioCompletionRatio: '',
  price: '',
  billingMode: 'per-token',
  billingExpr: '',
  requestRuleExpr: '',
  hasConflict: false,
} as unknown as ModelRatioData

function renderPanel(completionRatioInfo?: CompletionRatioInfo) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ModelPricingEditorPanel
        editData={editData}
        completionRatioInfo={completionRatioInfo}
      />
    </QueryClientProvider>
  )
}

/**
 * The lane toggle renders as a bare `input[type=checkbox]` with no accessible
 * name, so it cannot be queried by role+name. Reach it through the lane title
 * instead: title text → enclosing row → its single checkbox.
 */
const laneSwitch = async (title: string) => {
  const label = await screen.findByText(title)
  const row = label.closest('div')?.parentElement
  const toggle = row?.querySelector<HTMLInputElement>('input[type="checkbox"]')
  if (!toggle) throw new Error(`Expected a toggle for the "${title}" lane`)
  return toggle
}

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: [] },
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: {} },
  })
})

test('a locked model shows a banner naming the pinned ratio', async () => {
  renderPanel({ ratio: '3', locked: true })

  await waitFor(() => {
    expect(
      screen.getByText(
        /completion ratio for this model is fixed at 3 by the backend/i
      )
    ).toBeVisible()
  })
})

test('a locked model disables the completion price switch', async () => {
  renderPanel({ ratio: '3', locked: true })

  expect(await laneSwitch('Completion price')).toBeDisabled()
})

test('a locked model explains why the field is read-only', async () => {
  renderPanel({ ratio: '3', locked: true })

  await laneSwitch('Completion price')
  expect(
    screen.getByText(
      /Fixed by the backend at ratio 3\. This field only shows the converted price\./i
    )
  ).toBeVisible()
})

test('an unlocked model leaves the completion price editable', async () => {
  renderPanel({ ratio: '2', locked: false })

  expect(await laneSwitch('Completion price')).not.toBeDisabled()
  expect(screen.queryByText(/fixed at .* by the backend/i)).toBeNull()
})

test('a model with no metadata at all stays editable', async () => {
  // The backend only emits entries for models present in the ratio maps, so a
  // newly added model arrives without one. Treating that as locked would make
  // its completion price permanently uneditable.
  renderPanel(undefined)

  expect(await laneSwitch('Completion price')).not.toBeDisabled()
  expect(screen.queryByText(/fixed at .* by the backend/i)).toBeNull()
})

test('a locked entry with an unreadable ratio still locks the field', async () => {
  renderPanel({ ratio: '', locked: true })

  expect(await laneSwitch('Completion price')).toBeDisabled()
  // The ratio falls back to a dash rather than rendering "undefined".
  expect(screen.getByText(/fixed at - by the backend/i)).toBeVisible()
})

test('locking the completion lane does not disable other lanes', async () => {
  renderPanel({ ratio: '3', locked: true })

  expect(await laneSwitch('Completion price')).toBeDisabled()
  expect(await laneSwitch('Cache read price')).not.toBeDisabled()
})
