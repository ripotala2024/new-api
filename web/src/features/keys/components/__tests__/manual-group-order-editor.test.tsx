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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { ManualGroupOrderEditor } from '../manual-group-order-editor'

const options = [
  { value: 'premium', label: 'Premium', ratio: 1.5 },
  { value: 'standard', label: 'Standard', ratio: 1 },
  { value: 'backup', label: 'Backup', ratio: 0.8 },
  { value: 'auto', label: 'Auto' },
]

/**
 * The combobox trigger exposes its label as inner text rather than an
 * accessible name, so query the text and click the enclosing button — which is
 * what a user actually does.
 */
const addTrigger = () => {
  const label = screen.getByText('Add routing group')
  const button = label.closest('button')
  if (!button) throw new Error('add-routing-group trigger not found')
  return button
}

function renderEditor(value: string[], primaryGroup = 'premium') {
  const onChange = vi.fn()
  render(
    <ManualGroupOrderEditor
      value={value}
      primaryGroup={primaryGroup}
      options={options}
      onChange={onChange}
    />
  )
  return { onChange }
}

test('adding the first extra group seeds the primary group into position one', async () => {
  const user = userEvent.setup()
  const { onChange } = renderEditor([])

  await user.click(addTrigger())
  await user.click(screen.getByRole('option', { name: /Standard/i }))

  // Seeding is what keeps the groups[0] === group invariant true without the
  // operator having to add their own main group by hand.
  expect(onChange).toHaveBeenCalledWith(['premium', 'standard'])
})

test('the auto group is never offered as a routing candidate', async () => {
  const user = userEvent.setup()
  renderEditor([])

  await user.click(addTrigger())

  // auto is a different, mutually exclusive routing mode; offering it here
  // would let an operator build a state the backend cannot represent.
  expect(screen.queryByRole('option', { name: /^Auto$/i })).toBeNull()
})

test('already selected groups are not offered again', async () => {
  const user = userEvent.setup()
  renderEditor(['premium', 'standard'])

  await user.click(addTrigger())

  expect(screen.queryByRole('option', { name: /Standard/i })).toBeNull()
  expect(screen.getByRole('option', { name: /Backup/i })).toBeVisible()
})

test('removing down to one group clears the list entirely', async () => {
  const user = userEvent.setup()
  const { onChange } = renderEditor(['premium', 'standard'])

  await user.click(screen.getByRole('button', { name: /Remove standard/i }))

  // One entry means "no multi-group routing", which the payload encodes as an
  // empty list — keeping ['premium'] would enter the multi-group code path.
  expect(onChange).toHaveBeenCalledWith([])
})

test('removing from a longer list keeps the remaining order', async () => {
  const user = userEvent.setup()
  const { onChange } = renderEditor(['premium', 'standard', 'backup'])

  await user.click(screen.getByRole('button', { name: /Remove standard/i }))

  expect(onChange).toHaveBeenCalledWith(['premium', 'backup'])
})

test('moving an entry up reorders without dropping anything', async () => {
  const user = userEvent.setup()
  const { onChange } = renderEditor(['premium', 'standard', 'backup'])

  await user.click(screen.getByRole('button', { name: /Move backup up/i }))

  expect(onChange).toHaveBeenCalledWith(['premium', 'backup', 'standard'])
})

test('the first entry is marked as primary', () => {
  renderEditor(['premium', 'standard'])

  const primary = screen.getByText('Primary')
  expect(primary).toBeVisible()
  expect(primary.closest('[data-slot="manual-group-primary"]')).not.toBeNull()
})

test('a single-group state explains how to enable fallback', () => {
  renderEditor([])

  expect(
    screen.getByText(/Add a second group to allow fallback/i)
  ).toBeVisible()
})

test('a multi-group state reports how many groups are in the chain', () => {
  renderEditor(['premium', 'standard', 'backup'])

  expect(screen.getByText(/3 routing groups, tried in order/i)).toBeVisible()
})
