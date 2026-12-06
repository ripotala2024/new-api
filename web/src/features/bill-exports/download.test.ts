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
import { describe, expect, it, vi } from 'vitest'

import { billTicketPath, downloadBillFile, MAX_BUFFERED_BILL_BYTES } from './download'

const ticket = '/api/bill/download/abc.DEF_123-xyz'
type Options = Parameters<typeof downloadBillFile>[0]

function fixture(overrides: Partial<Options> = {}) {
  const calls: string[] = []
  const write = vi.fn(async (_data: Uint8Array) => {})
  const close = vi.fn(async () => {})
  const abort = vi.fn(async () => {})
  const saveBlob = vi.fn((_name: string, _blob: Blob) => {})
  const options: Options = {
    file: { name: 'bill.xlsx', bytes: 4 },
    issueTicket: async () => {
      calls.push('ticket')
      return { url: ticket }
    },
    authHeaders: async () => ({ Authorization: 'Bearer fixture' }),
    assertSession: () => {},
    picker: async () => {
      calls.push('picker')
      return { createWritable: async () => ({ write, close, abort }) }
    },
    request: async (path, init) => {
      calls.push('get')
      expect(path).toBe(ticket)
      expect(init?.redirect).toBe('error')
      expect(init?.headers).toEqual({ Authorization: 'Bearer fixture' })
      return response([1, 2, 3, 4])
    },
    saveBlob,
    ...overrides,
  }
  return { options, calls, write, close, abort, saveBlob }
}

function response(bytes: number[], extraHeaders: Record<string, string> = {}) {
  return new Response(Uint8Array.from(bytes), {
    headers: { 'Content-Disposition': 'attachment; filename="bill.xlsx"', ...extraHeaders },
  })
}

describe('authenticated bill file downloads', () => {
  it('accepts only the signed ticket route', () => {
    expect(billTicketPath(ticket)).toBe(ticket)
    for (const invalid of [
      '//evil.example/a', '/api/user/self', ticket + '?query=1',
      ticket + '/..', 'https://evil.example/a', '/api/bill/download/a%2fb.c', null,
    ]) expect(billTicketPath(invalid)).toBeNull()
  })

  it('chooses the disk destination before minting a ticket and streams bytes', async () => {
    const f = fixture()
    await downloadBillFile(f.options)
    expect(f.calls).toEqual(['picker', 'ticket', 'get'])
    // Fetch's stream may return a typed array from a different JS realm.
    // Assert the actual ordered bytes rather than its prototype identity.
    expect(f.write).toHaveBeenCalledOnce()
    const written = f.write.mock.calls[0]?.[0]
    expect(ArrayBuffer.isView(written)).toBe(true)
    expect(Array.from(written ?? [])).toEqual([1, 2, 3, 4])
    expect(f.close).toHaveBeenCalledOnce()
    expect(f.abort).not.toHaveBeenCalled()
  })

  it('supports small bounded downloads without a disk picker', async () => {
    const f = fixture({ picker: null })
    await downloadBillFile(f.options)
    expect(f.saveBlob).toHaveBeenCalledOnce()
    expect(f.saveBlob.mock.calls[0]?.[1].size).toBe(4)
  })

  it('refuses large buffered downloads before obtaining a ticket', async () => {
    const f = fixture({ picker: null, file: { name: 'bill.zip', bytes: MAX_BUFFERED_BILL_BYTES + 1 } })
    await expect(downloadBillFile(f.options)).rejects.toThrow('Large bill downloads')
    expect(f.calls).toEqual([])
  })

  it.each([{ bytes: [1, 2] }, { bytes: [1, 2, 3, 4, 5] }])('aborts incomplete or oversized streams (%j)', async ({ bytes }) => {
    const f = fixture({ request: async () => response(bytes) })
    await expect(downloadBillFile(f.options)).rejects.toThrow()
    expect(f.close).not.toHaveBeenCalled()
    expect(f.abort).toHaveBeenCalledOnce()
  })

  it('rejects an HTML success page before opening the destination', async () => {
    const f = fixture({ request: async () => new Response('<html>') })
    await expect(downloadBillFile(f.options)).rejects.toThrow()
    expect(f.write).not.toHaveBeenCalled()
    expect(f.close).not.toHaveBeenCalled()
  })

  it('does not request files without live auth or a valid ticket', async () => {
    for (const overrides of [
      { authHeaders: async () => ({}) },
      { issueTicket: async () => ({ url: '/api/user/self' }) },
    ]) {
      const f = fixture(overrides)
      await expect(downloadBillFile(f.options)).rejects.toThrow()
      expect(f.calls).not.toContain('get')
    }
  })

  it('stops if the session changes during ticket issuance', async () => {
    let changed = false
    const f = fixture({
      issueTicket: async () => {
        changed = true
        return { url: ticket }
      },
      assertSession: () => {
        if (changed) throw new Error('session changed')
      },
    })
    await expect(downloadBillFile(f.options)).rejects.toThrow('session changed')
    expect(f.calls).not.toContain('get')
  })
})
