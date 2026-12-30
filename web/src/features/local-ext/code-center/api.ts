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
  CodeCenterStats,
  CodeOperationExportPayload,
  GetOperationHistoryParams,
  OperationHistoryPage,
} from './types'

export async function getCodeCenterStats(): Promise<
  ApiResponse<CodeCenterStats>
> {
  const res = await api.get('/api/code-center/stats')
  return res.data
}

export async function getOperationHistory(
  params: GetOperationHistoryParams
): Promise<ApiResponse<OperationHistoryPage>> {
  const searchParams = new URLSearchParams()
  if (params.p) searchParams.set('p', String(params.p))
  if (params.page_size) searchParams.set('page_size', String(params.page_size))
  if (params.code_type) searchParams.set('code_type', params.code_type)
  if (params.keyword) searchParams.set('keyword', params.keyword)
  if (params.operation_type) {
    searchParams.set('operation_type', params.operation_type)
  }
  if (params.result) searchParams.set('result', params.result)
  if (params.batch_no) searchParams.set('batch_no', params.batch_no)
  if (params.operator_id) searchParams.set('operator_id', params.operator_id)
  if (params.created_from) {
    searchParams.set('created_from', String(params.created_from))
  }
  if (params.created_to) {
    searchParams.set('created_to', String(params.created_to))
  }
  const res = await api.get(`/api/code-center/history?${searchParams.toString()}`)
  return res.data
}

export async function createOperationHistoryExportLog(
  payload: CodeOperationExportPayload
): Promise<ApiResponse<null>> {
  const res = await api.post('/api/code-center/history/export', payload)
  return res.data
}
