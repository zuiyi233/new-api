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
  GetRedemptionsParams,
  GetRedemptionsResponse,
  Redemption,
  RedemptionBatchSummary,
  RedemptionFormData,
  RedemptionImportPayload,
  SearchRedemptionsParams,
} from './types'

const REDEMPTION_API_BASE = '/api/code-center/redemptions'

function buildRedemptionSearchParams(params: GetRedemptionsParams = {}) {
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

export async function getRedemptions(
  params: GetRedemptionsParams = {}
): Promise<GetRedemptionsResponse> {
  const searchParams = buildRedemptionSearchParams(params)
  const res = await api.get(`${REDEMPTION_API_BASE}?${searchParams.toString()}`)
  return res.data
}

export async function searchRedemptions(
  params: SearchRedemptionsParams
): Promise<GetRedemptionsResponse> {
  const searchParams = buildRedemptionSearchParams(params)
  const res = await api.get(
    `${REDEMPTION_API_BASE}/search?${searchParams.toString()}`
  )
  return res.data
}

export async function getRedemption(
  id: number
): Promise<ApiResponse<Redemption>> {
  const res = await api.get(`${REDEMPTION_API_BASE}/${id}`)
  return res.data
}

export async function createRedemption(
  data: RedemptionFormData
): Promise<ApiResponse<string[]>> {
  const res = await api.post(REDEMPTION_API_BASE, data)
  return res.data
}

export async function updateRedemption(
  data: RedemptionFormData & { id: number }
): Promise<ApiResponse<Redemption>> {
  const res = await api.put(REDEMPTION_API_BASE, data)
  return res.data
}

export async function updateRedemptionStatus(
  id: number,
  status: number
): Promise<ApiResponse<Redemption>> {
  const res = await api.put(`${REDEMPTION_API_BASE}?status_only=true`, {
    id,
    status,
  })
  return res.data
}

export async function deleteRedemption(id: number): Promise<ApiResponse> {
  const res = await api.delete(`${REDEMPTION_API_BASE}/${id}`)
  return res.data
}

export async function batchDeleteRedemptions(
  ids: number[]
): Promise<ApiResponse<number>> {
  const res = await api.post(`${REDEMPTION_API_BASE}/batch/delete`, { ids })
  return res.data
}

export async function batchUpdateRedemptionStatus(
  ids: number[],
  status: number
): Promise<ApiResponse<number>> {
  const res = await api.post(`${REDEMPTION_API_BASE}/batch/status`, {
    ids,
    status,
  })
  return res.data
}

export async function getRedemptionBatches(): Promise<
  ApiResponse<RedemptionBatchSummary[]>
> {
  const res = await api.get(`${REDEMPTION_API_BASE}/batches?limit=100`)
  return res.data
}

export async function previewRedemptionImport(
  payload: RedemptionImportPayload
): Promise<ApiResponse> {
  const res = await api.post(`${REDEMPTION_API_BASE}/import/preview`, payload)
  return res.data
}

export async function importRedemptions(
  payload: RedemptionImportPayload
): Promise<ApiResponse> {
  const res = await api.post(`${REDEMPTION_API_BASE}/import`, payload)
  return res.data
}
