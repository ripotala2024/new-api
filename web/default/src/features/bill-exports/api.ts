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
import { isAxiosError } from 'axios'

import { api } from '@/lib/api'

import type {
  ApiEnvelope,
  Bill,
  BillCreateResult,
  BillExportList,
  BillExportRequest,
  DownloadTicket,
} from './model'

const BASE_PATH = '/api/bill/exports'
const REQUEST_CONFIG = { skipBusinessError: true, skipErrorHandler: true }

export function billErrorMessage(error: unknown, fallback: string): string {
  if (isAxiosError<ApiEnvelope<unknown>>(error)) {
    return error.response?.data?.message || fallback
  }
  return error instanceof Error && error.message ? error.message : fallback
}

function unwrap<T>(envelope: ApiEnvelope<T>, fallback: string): T {
  if (!envelope.success || envelope.data == null) {
    throw new Error(envelope.message || fallback)
  }
  return envelope.data
}

export async function getBillExports(): Promise<BillExportList> {
  const response = await api.get<ApiEnvelope<BillExportList>>(
    BASE_PATH,
    REQUEST_CONFIG
  )
  return unwrap(response.data, 'Failed to load bills')
}

export async function getBillExport(id: string): Promise<Bill> {
  const response = await api.get<ApiEnvelope<Bill>>(
    `${BASE_PATH}/${encodeURIComponent(id)}`,
    REQUEST_CONFIG
  )
  return unwrap(response.data, 'Failed to load bill')
}

export async function createBillExport(
  request: BillExportRequest
): Promise<BillCreateResult> {
  try {
    const response = await api.post<ApiEnvelope<Bill>>(
      BASE_PATH,
      request,
      REQUEST_CONFIG
    )
    const bill = unwrap(response.data, 'Failed to create bill')
    return { outcome: response.status === 200 ? 'reused' : 'created', bill }
  } catch (error) {
    if (isAxiosError<ApiEnvelope<Bill>>(error) && error.response?.status === 409) {
      return {
        outcome: 'conflict',
        message: error.response.data?.message,
      }
    }
    throw error
  }
}

async function postBillAction(id: string, action: string): Promise<Bill> {
  const response = await api.post<ApiEnvelope<Bill>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/${action}`,
    undefined,
    REQUEST_CONFIG
  )
  return unwrap(response.data, 'Failed to update bill')
}

export function cancelBillExport(id: string): Promise<Bill> {
  return postBillAction(id, 'cancel')
}

export function retryBillExport(id: string): Promise<Bill> {
  return postBillAction(id, 'retry')
}

export function regenerateBillExport(id: string): Promise<Bill> {
  return postBillAction(id, 'regenerate')
}

export async function createBillDownloadTicket(
  id: string,
  fileId: string
): Promise<DownloadTicket> {
  const response = await api.post<ApiEnvelope<DownloadTicket>>(
    `${BASE_PATH}/${encodeURIComponent(id)}/download-ticket`,
    { file_id: fileId },
    REQUEST_CONFIG
  )
  return unwrap(response.data, 'Failed to prepare download')
}
