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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { TagUsableGroupsEditor } from '../tag-usable-groups-editor'

const INITIAL = JSON.stringify({
  vip: { premium: 'Premium access' },
  default: { basic: 'Basic access' },
})

function Fixture(props: { onChange?: (v: string) => void }) {
  const [value, setValue] = useState(INITIAL)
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
      <TagUsableGroupsEditor
        value={value}
        groupOptions={['basic', 'premium', 'enterprise']}
        onChange={(v) => {
          setValue(v)
          props.onChange?.(v)
        }}
      />
    </QueryClientProvider>
  )
}

function tagSection(name: string) {
  const heading = screen.getByText(name)
  const section = heading.closest('div.rounded-lg')
  if (!section) throw new Error(`no section for tag ${name}`)
  return section as HTMLElement
}

describe('tag usable groups editor', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('lists each tag with its groups and descriptions', () => {
    render(<Fixture />)

    expect(screen.getByText('vip')).toBeVisible()
    expect(screen.getByText('default')).toBeVisible()
    // The default tag backs users without one, so it is called out.
    expect(screen.getByText('Applies to users without a tag')).toBeVisible()

    const vip = tagSection('vip')
    expect(
      within(vip).getByRole('textbox', { name: 'Display description' })
    ).toHaveValue('Premium access')
  })

  it('serializes edits back to the nested tag/group shape', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Fixture onChange={onChange} />)

    const vip = tagSection('vip')
    const desc = within(vip).getByRole('textbox', {
      name: 'Display description',
    })
    await user.clear(desc)
    await user.type(desc, 'VIP only')

    await waitFor(() => expect(onChange).toHaveBeenCalled())
    const last = onChange.mock.calls.at(-1)?.[0] as string
    expect(JSON.parse(last)).toEqual({
      vip: { premium: 'VIP only' },
      default: { basic: 'Basic access' },
    })
  })

  it('removing a tag drops all of its rules', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(<Fixture onChange={onChange} />)

    await user.click(
      within(tagSection('vip')).getByRole('button', { name: 'Remove tag' })
    )

    await waitFor(() => expect(onChange).toHaveBeenCalled())
    const last = onChange.mock.calls.at(-1)?.[0] as string
    expect(JSON.parse(last)).toEqual({ default: { basic: 'Basic access' } })
  })

  // service/tag_rename.go reservedTagNames rejects it, so the button must not
  // let the admin reach a doomed request.
  it('disables renaming the reserved default tag', () => {
    render(<Fixture />)

    expect(
      within(tagSection('default')).getByRole('button', {
        name: 'Rename tag with cascade',
      })
    ).toBeDisabled()
    expect(
      within(tagSection('vip')).getByRole('button', {
        name: 'Rename tag with cascade',
      })
    ).toBeEnabled()
  })

  it('previews a tag rename before executing it', async () => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          old_name: 'vip',
          new_name: 'gold',
          name_valid: true,
          new_conflict: false,
          affected_users: 7,
        },
      },
    } as never)
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { users: 7, option_updated: true } },
    } as never)

    render(<Fixture />)
    await user.click(
      within(tagSection('vip')).getByRole('button', {
        name: 'Rename tag with cascade',
      })
    )

    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByRole('textbox', { name: 'New tag name' }),
      'gold'
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Preview impact' })
    )

    await waitFor(() =>
      expect(get).toHaveBeenCalledWith('/api/tag/rename/preview', {
        params: { old_name: 'vip', new_name: 'gold' },
      })
    )
    expect(within(dialog).getByText('Affected users: 7')).toBeVisible()
    // Nothing is written until the second step.
    expect(post).not.toHaveBeenCalled()

    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm rename' })
    )
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/tag/rename', {
        old_name: 'vip',
        new_name: 'gold',
        dry_run: false,
      })
    )
  })

  it('blocks confirming when the target tag name already exists', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          old_name: 'vip',
          new_name: 'default',
          name_valid: true,
          new_conflict: true,
          affected_users: 3,
        },
      },
    } as never)
    const post = vi.spyOn(api, 'post')

    render(<Fixture />)
    await user.click(
      within(tagSection('vip')).getByRole('button', {
        name: 'Rename tag with cascade',
      })
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByRole('textbox', { name: 'New tag name' }),
      'taken'
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Preview impact' })
    )

    expect(
      await within(dialog).findByText(
        'That tag name already exists. Pick another one.'
      )
    ).toBeVisible()
    expect(
      within(dialog).getByRole('button', { name: 'Confirm rename' })
    ).toBeDisabled()
    expect(post).not.toHaveBeenCalled()
  })

  it('rejects a client-side invalid name without calling the backend', async () => {
    const user = userEvent.setup()
    const get = vi.spyOn(api, 'get')

    render(<Fixture />)
    await user.click(
      within(tagSection('vip')).getByRole('button', {
        name: 'Rename tag with cascade',
      })
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByRole('textbox', { name: 'New tag name' }),
      'vip'
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Preview impact' })
    )

    expect(
      within(dialog).getByText('New tag name must differ from the current one')
    ).toBeVisible()
    expect(get).not.toHaveBeenCalled()
  })
})
