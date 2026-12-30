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
  GetRegistrationCodesParams,
  GetRegistrationCodesResponse,
  RegistrationCode,
  RegistrationCodeBatchSummary,
  RegistrationCodeFormData,
  RegistrationCodeImportPayload,
  RegistrationCodeUsage,
} from './types'

function buildRegistrationCodeSearchParams(
  params: GetRegistrationCodesParams = {}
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

export async function getRegistrationCodes(
  params: GetRegistrationCodesParams = {}
): Promise<GetRegistrationCodesResponse> {
  const searchParams = buildRegistrationCodeSearchParams(params)
  const res = await api.get(`/api/registration-code/?${searchParams.toString()}`)
  return res.data
}

export async function searchRegistrationCodes(
  params: GetRegistrationCodesParams = {}
): Promise<GetRegistrationCodesResponse> {
  const searchParams = buildRegistrationCodeSearchParams(params)
  const res = await api.get(
    `/api/registration-code/search?${searchParams.toString()}`
  )
  return res.data
}

export async function getRegistrationCode(
  id: number
): Promise<ApiResponse<RegistrationCode>> {
  const res = await api.get(`/api/registration-code/${id}`)
  return res.data
}

export async function createRegistrationCode(
  data: RegistrationCodeFormData
): Promise<ApiResponse<string[]>> {
  const res = await api.post('/api/registration-code/', data)
  return res.data
}

export async function updateRegistrationCode(
  data: RegistrationCodeFormData & { id: number }
): Promise<ApiResponse<RegistrationCode>> {
  const res = await api.put('/api/registration-code/', data)
  return res.data
}

export async function updateRegistrationCodeStatus(
  id: number,
  status: number
): Promise<ApiResponse<RegistrationCode>> {
  const res = await api.put('/api/registration-code/?status_only=true', {
    id,
    status,
  })
  return res.data
}

export async function deleteRegistrationCode(
  id: number
): Promise<ApiResponse> {
  const res = await api.delete(`/api/registration-code/${id}`)
  return res.data
}

export async function batchDeleteRegistrationCodes(
  ids: number[]
): Promise<ApiResponse> {
  const res = await api.post('/api/registration-code/batch/delete', { ids })
  return res.data
}

export async function batchUpdateRegistrationCodeStatus(
  ids: number[],
  status: number
): Promise<ApiResponse> {
  const res = await api.post('/api/registration-code/batch/status', {
    ids,
    status,
  })
  return res.data
}

export async function getRegistrationCodeBatches(): Promise<
  ApiResponse<RegistrationCodeBatchSummary[]>
> {
  const res = await api.get('/api/registration-code/batches?limit=100')
  return res.data
}

export async function getRegistrationCodeUsages(
  codeId: number
): Promise<ApiResponse<RegistrationCodeUsage[]>> {
  const res = await api.get(
    `/api/registration-code/usage?registration_code_id=${codeId}`
  )
  return res.data
}

export async function previewRegistrationCodeImport(
  payload: RegistrationCodeImportPayload
): Promise<ApiResponse> {
  const res = await api.post('/api/registration-code/import/preview', payload)
  return res.data
}

export async function importRegistrationCodes(
  payload: RegistrationCodeImportPayload
): Promise<ApiResponse> {
  const res = await api.post('/api/registration-code/import', payload)
  return res.data
}
