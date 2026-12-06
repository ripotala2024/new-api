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
export const MAX_BUFFERED_BILL_BYTES = 16 * 1024 * 1024

export type BillDownloadFile = { name: string; bytes: number }
type BillWriter = {
  write: (data: Uint8Array) => Promise<void>
  close: () => Promise<void>
  abort: () => Promise<void>
}
type SavePicker = (options: { suggestedName: string }) => Promise<{
  createWritable: () => Promise<BillWriter>
}>

type DownloadOptions = {
  file: BillDownloadFile
  issueTicket: () => Promise<{ url: string }>
  authHeaders: () => Promise<Record<string, string>>
  assertSession: () => void
  signal?: AbortSignal
  picker?: SavePicker | null
  request?: typeof fetch
  saveBlob?: (name: string, blob: Blob) => void
}

// Only the server's signed, base64url ticket path is accepted. In particular,
// never send a dashboard Authorization header to an arbitrary same-origin API.
export function billTicketPath(value: unknown): string | null {
  return typeof value === 'string' &&
    /^\/api\/bill\/download\/[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/.test(value)
    ? value
    : null
}

function saveBrowserBlob(name: string, blob: Blob) {
  const url = URL.createObjectURL(blob)
  try {
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = name
    anchor.click()
  } finally {
    // Allow the browser's download manager to acquire the object URL first.
    setTimeout(() => URL.revokeObjectURL(url), 30_000)
  }
}

/** Invoke directly from the download click, before losing user activation. */
export async function downloadBillFile(options: DownloadOptions): Promise<void> {
  const { file, assertSession, signal } = options
  const failed = () => new Error('Failed to download bill file')
  if (
    !file.name || file.name === '.' || file.name === '..' ||
    /[\\/\u0000-\u001f\u007f]/.test(file.name) ||
    !Number.isSafeInteger(file.bytes) || file.bytes < 0
  ) throw failed()

  assertSession()
  signal?.throwIfAborted()
  const browserPicker = (globalThis as typeof globalThis & {
    showSaveFilePicker?: SavePicker
  }).showSaveFilePicker
  const picker = options.picker === undefined
    ? browserPicker?.bind(globalThis)
    : options.picker
  // Request a file handle synchronously with the click, before ticket/network
  // work. Unsupported browsers must not try to buffer multi-GB archives.
  if (!picker && file.bytes > MAX_BUFFERED_BILL_BYTES) {
    throw new Error('Large bill downloads require a browser with direct file saving support')
  }
  const handle = picker ? await picker({ suggestedName: file.name }) : null
  assertSession()
  signal?.throwIfAborted()
  const ticket = billTicketPath((await options.issueTicket()).url)
  if (!ticket) throw new Error('The download address is invalid')
  const headers = await options.authHeaders()
  assertSession()
  signal?.throwIfAborted()
  if (!headers.Authorization?.startsWith('Bearer ')) throw failed()

  const response = await (options.request ?? fetch)(ticket, {
    method: 'GET',
    headers,
    credentials: 'same-origin',
    cache: 'no-store',
    redirect: 'error',
    referrerPolicy: 'no-referrer',
    signal,
  })
  let writer: BillWriter | null = null
  let reader: ReadableStreamDefaultReader<Uint8Array> | null = null
  let completed = false
  try {
    assertSession()
    signal?.throwIfAborted()
    if (
      response.status !== 200 || response.redirected || !response.body ||
      !/^attachment(?:\s*;|$)/i.test(response.headers.get('Content-Disposition') ?? '')
    ) throw failed()
    const contentLength = response.headers.get('Content-Length')
    if (contentLength !== null && !response.headers.get('Content-Encoding') &&
      (!/^\d+$/.test(contentLength) || Number(contentLength) !== file.bytes)) {
      throw failed()
    }
    reader = response.body.getReader()
    if (handle) writer = await handle.createWritable()
    const parts: ArrayBuffer[] = []
    let received = 0
    for (;;) {
      assertSession()
      signal?.throwIfAborted()
      const { done, value } = await reader.read()
      if (done) break
      assertSession()
      signal?.throwIfAborted()
      received += value.byteLength
      if (received > file.bytes || (!writer && received > MAX_BUFFERED_BILL_BYTES)) {
        throw failed()
      }
      if (writer) await writer.write(value)
      else parts.push(Uint8Array.from(value).buffer)
    }
    if (received !== file.bytes) throw failed()
    assertSession()
    signal?.throwIfAborted()
    if (writer) await writer.close()
    else (options.saveBlob ?? saveBrowserBlob)(file.name, new Blob(parts, {
      type: 'application/octet-stream',
    }))
    completed = true
  } finally {
    if (!completed) {
      if (writer) await writer.abort().catch(() => undefined)
      if (reader) await reader.cancel().catch(() => undefined)
      else if (response.body) await response.body.cancel().catch(() => undefined)
    }
    reader?.releaseLock()
  }
}
