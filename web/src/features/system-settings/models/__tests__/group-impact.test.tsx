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
import { zodResolver } from '@hookform/resolvers/zod'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { z } from 'zod'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { positiveIntegerSchema } from '../../utils/numeric-field'
import { GroupRatioForm } from '../group-ratio-form'

const defaults = {
  GroupRatio: '{"default":1,"vip":0.8}',
  TopupGroupRatio: '{"vip":1.2}',
  UserUsableGroups: '{"default":"Standard access","vip":"Premium access"}',
  TagUsableGroups: '{}',
  GroupGroupRatio: '{}',
  AutoGroups: '["default","vip"]',
  MaxTokenAutoGroups: 5,
  DefaultUseAutoGroup: false,
  GroupSpecialUsableGroup: '{}',
}

const schema = z.object({
  GroupRatio: z.string(),
  TopupGroupRatio: z.string(),
  UserUsableGroups: z.string(),
  TagUsableGroups: z.string(),
  GroupGroupRatio: z.string(),
  AutoGroups: z.string(),
  MaxTokenAutoGroups: positiveIntegerSchema('Enter a positive integer'),
  DefaultUseAutoGroup: z.boolean(),
  GroupSpecialUsableGroup: z.string(),
})

function Fixture(props: {
  onSave?: (values: typeof defaults) => Promise<void>
}) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const form = useForm({
    defaultValues: defaults,
    resolver: zodResolver(schema),
  })
  const [client] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          mutations: { retry: false },
          queries: { retry: false },
        },
      })
  )
  return (
    <QueryClientProvider client={client}>
      <SettingsPageProvider actionsContainer={actions}>
        <div ref={setActions} />
        <GroupRatioForm
          form={form}
          onSave={props.onSave ?? (async () => {})}
          isSaving={false}
        />
      </SettingsPageProvider>
    </QueryClientProvider>
  )
}

const impact = (overrides: Record<string, unknown> = {}) => ({
  group_name: 'vip',
  kind: 'delete',
  tokens: 3,
  tokens_remain_others: 1,
  tokens_become_empty: 2,
  tokens_head_broken: 0,
  users: 4,
  options: ['GroupRatio', 'UserUsableGroups'],
  critical: [
    {
      id: 1,
      name: 'tok-a',
      user_id: 7,
      username: 'alice',
      bucket: 'become_empty',
    },
  ],
  critical_truncated: false,
  ...overrides,
})

function mockImpact(data: Record<string, unknown> = {}) {
  return vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: impact(data) } } as never)
}

/** The vip row is the second group row; default is reserved. */
function vipRow() {
  return screen.getAllByRole('row')[2]
}

describe('group impact confirmation', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('previews impact before deleting a persisted group and cascades on confirm', async () => {
    const user = userEvent.setup()
    const get = mockImpact()
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: {
          tokens: 3,
          tokens_became_empty: 2,
          users: 4,
          options_updated: ['GroupRatio'],
        },
      },
    } as never)

    render(<Fixture />)
    await user.click(within(vipRow()).getByRole('button', { name: 'Delete' }))

    await waitFor(() =>
      expect(get).toHaveBeenCalledWith('/api/group/impact', {
        params: { group_name: 'vip', kind: 'delete' },
      })
    )

    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByText('Affected tokens: 3')).toBeVisible()
    expect(within(dialog).getByText('Will have no group left: 2')).toBeVisible()
    expect(within(dialog).getByText('Affected users: 4')).toBeVisible()
    // The row must still be present: nothing is removed until confirmation.
    // The open modal hides background content from the accessibility tree,
    // so these have to be queried with `hidden`.
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', {
          name: 'Group name',
          hidden: true,
        })
        .map((input) => input.value)
    ).toEqual(['default', 'vip'])

    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm delete' })
    )

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/group/delete', {
        group_name: 'vip',
        dry_run: false,
      })
    )
  })

  it('does not call the backend when the delete dialog is cancelled', async () => {
    const user = userEvent.setup()
    mockImpact()
    const post = vi.spyOn(api, 'post')

    render(<Fixture />)
    await user.click(within(vipRow()).getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(post).not.toHaveBeenCalled()
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
        .map((input) => input.value)
    ).toEqual(['default', 'vip'])
  })

  it('deletes an unsaved group locally without any impact lookup', async () => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get')

    render(<Fixture />)
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
        .map((input) => input.value)
    ).toEqual(['group_1', 'default', 'vip'])

    // The freshly added row is the first group row.
    await user.click(
      within(screen.getAllByRole('row')[1]).getByRole('button', {
        name: 'Delete',
      })
    )

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(get).not.toHaveBeenCalled()
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
        .map((input) => input.value)
    ).toEqual(['default', 'vip'])
  })

  // service/group_delete.go validateDelete rejects default/auto, so the button
  // must be disabled rather than letting the admin confirm and then fail.
  it('disables deleting the reserved default group', async () => {
    render(<Fixture />)

    const rows = screen.getAllByRole('row')
    const names = screen
      .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
      .map((input) => input.value)
    expect(names).toEqual(['default', 'vip'])

    expect(
      within(rows[1]).getByRole('button', { name: 'Delete' })
    ).toBeDisabled()
    expect(
      within(rows[2]).getByRole('button', { name: 'Delete' })
    ).toBeEnabled()
  })

  it('warns before unselecting but keeps the change local and reversible', async () => {
    const user = userEvent.setup()
    const get = mockImpact({
      kind: 'unselect',
      tokens_become_empty: 0,
      tokens_head_broken: 2,
      critical: [
        {
          id: 9,
          name: 'tok-b',
          user_id: 7,
          username: 'alice',
          bucket: 'head_broken',
        },
      ],
    })
    const post = vi.spyOn(api, 'post')
    const onSave = vi.fn(async (_values: typeof defaults) => {})

    render(<Fixture onSave={onSave} />)
    const checkbox = within(vipRow()).getByRole('checkbox', {
      name: 'User selectable',
    })
    expect(checkbox).toBeChecked()
    await user.click(checkbox)

    await waitFor(() =>
      expect(get).toHaveBeenCalledWith('/api/group/impact', {
        params: { group_name: 'vip', kind: 'unselect' },
      })
    )

    const dialog = screen.getByRole('dialog')
    expect(
      within(dialog).getByText('Primary group becomes unusable: 2')
    ).toBeVisible()
    // Still selectable until the admin agrees.
    expect(checkbox).toBeChecked()

    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm unselect' })
    )

    await waitFor(() => expect(checkbox).not.toBeChecked())
    // Unselect must stay reversible, so it rides the page save instead of
    // cascading immediately.
    expect(post).not.toHaveBeenCalled()

    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    const saved = onSave.mock.calls[0][0]
    expect(JSON.parse(saved.UserUsableGroups)).toEqual({
      default: 'Standard access',
    })
    // The group itself is kept; only its user visibility changed.
    expect(JSON.parse(saved.GroupRatio)).toEqual({ default: 1, vip: 0.8 })
  })

  it('re-checking user selectable needs no confirmation', async () => {
    const user = userEvent.setup()
    mockImpact({ kind: 'unselect' })

    render(<Fixture />)
    const checkbox = within(vipRow()).getByRole('checkbox', {
      name: 'User selectable',
    })
    await user.click(checkbox)
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm unselect' })
    )
    await waitFor(() => expect(checkbox).not.toBeChecked())

    // Re-spying returns the same spy with its earlier calls, so clear the
    // unselect lookup recorded above before asserting on the re-check.
    const get = vi.spyOn(api, 'get')
    get.mockClear()
    await user.click(checkbox)

    expect(checkbox).toBeChecked()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(get).not.toHaveBeenCalled()
  })
})
