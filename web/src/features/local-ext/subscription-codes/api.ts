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
import { api } from '@/lib/api'

import type {
  ApiResponse,
  GetSubscriptionCodesParams,
  GetSubscriptionCodesResponse,
  SubscriptionCode,
  SubscriptionCodeBatchSummary,
  SubscriptionCodeFormData,
  SubscriptionCodeImportPayload,
  SubscriptionCodeUsage,
} from './types'

function buildSubscriptionCodeSearchParams(
  params: GetSubscriptionCodesParams = {}
) {
  const { p = 1, page_size = 10, ...filters } = params
  const searchParams = new URLSearchParams()
  searchParams.set('p', String(p))
  searchParams.set('page_size', String(page_size))

  Object.entries(filters).forEach(([key, value]) => {
    if (value !== undefined && value !== '' && value !== null) {
      searchParams.set(key, String(value))
    }
  })

  return searchParams
}

export async function getSubscriptionCodes(
  params: GetSubscriptionCodesParams = {}
): Promise<GetSubscriptionCodesResponse> {
  const searchParams = buildSubscriptionCodeSearchParams(params)
  const res = await api.get(`/api/subscription-code/?${searchParams.toString()}`)
  return res.data
}

export async function searchSubscriptionCodes(
  params: GetSubscriptionCodesParams = {}
): Promise<GetSubscriptionCodesResponse> {
  const searchParams = buildSubscriptionCodeSearchParams(params)
  const res = await api.get(
    `/api/subscription-code/search?${searchParams.toString()}`
  )
  return res.data
}

export async function getSubscriptionCode(
  id: number
): Promise<ApiResponse<SubscriptionCode>> {
  const res = await api.get(`/api/subscription-code/${id}`)
  return res.data
}

export async function createSubscriptionCode(
  data: SubscriptionCodeFormData
): Promise<ApiResponse<string[]>> {
  const res = await api.post('/api/subscription-code/', data)
  return res.data
}

export async function updateSubscriptionCode(
  data: SubscriptionCodeFormData & { id: number }
): Promise<ApiResponse<SubscriptionCode>> {
  const res = await api.put('/api/subscription-code/', data)
  return res.data
}

export async function updateSubscriptionCodeStatus(
  id: number,
  status: number
): Promise<ApiResponse<SubscriptionCode>> {
  const res = await api.put('/api/subscription-code/?status_only=true', {
    id,
    status,
  })
  return res.data
}

export async function deleteSubscriptionCode(
  id: number
): Promise<ApiResponse> {
  const res = await api.delete(`/api/subscription-code/${id}`)
  return res.data
}

export async function batchDeleteSubscriptionCodes(
  ids: number[]
): Promise<ApiResponse> {
  const res = await api.post('/api/subscription-code/batch/delete', { ids })
  return res.data
}

export async function batchUpdateSubscriptionCodeStatus(
  ids: number[],
  status: number
): Promise<ApiResponse> {
  const res = await api.post('/api/subscription-code/batch/status', {
    ids,
    status,
  })
  return res.data
}

export async function getSubscriptionCodeBatches(): Promise<
  ApiResponse<SubscriptionCodeBatchSummary[]>
> {
  const res = await api.get('/api/subscription-code/batches?limit=100')
  return res.data
}

export async function getSubscriptionCodeUsages(
  codeId: number
): Promise<ApiResponse<SubscriptionCodeUsage[]>> {
  const res = await api.get(
    `/api/subscription-code/usage?subscription_code_id=${codeId}`
  )
  return res.data
}

export async function previewSubscriptionCodeImport(
  payload: SubscriptionCodeImportPayload
): Promise<ApiResponse> {
  const res = await api.post('/api/subscription-code/import/preview', payload)
  return res.data
}

export async function importSubscriptionCodes(
  payload: SubscriptionCodeImportPayload
): Promise<ApiResponse> {
  const res = await api.post('/api/subscription-code/import', payload)
  return res.data
}
