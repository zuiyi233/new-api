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
  AuditResult,
  CompensationTask,
  CompensationTaskList,
} from './types'

export async function listCompensationTasks(params: {
  status?: string
  page?: number
  page_size?: number
}): Promise<ApiResponse<CompensationTaskList>> {
  const res = await api.get<ApiResponse<CompensationTaskList>>(
    '/api/ext/billingguard/compensation-tasks',
    { params }
  )
  return res.data
}

export async function getCompensationTask(
  id: number
): Promise<ApiResponse<CompensationTask>> {
  const res = await api.get<ApiResponse<CompensationTask>>(
    `/api/ext/billingguard/compensation-tasks/${id}`
  )
  return res.data
}

export async function confirmCompensationTask(
  id: number,
  payload: { amount: number; notes?: string }
): Promise<ApiResponse<CompensationTask>> {
  const res = await api.post<ApiResponse<CompensationTask>>(
    `/api/ext/billingguard/compensation-tasks/${id}/confirm`,
    payload
  )
  return res.data
}

export async function dismissCompensationTask(
  id: number,
  payload: { notes?: string }
): Promise<ApiResponse<CompensationTask>> {
  const res = await api.post<ApiResponse<CompensationTask>>(
    `/api/ext/billingguard/compensation-tasks/${id}/dismiss`,
    payload
  )
  return res.data
}

export async function executeCompensationTask(
  id: number,
  payload: { notes?: string }
): Promise<ApiResponse<CompensationTask>> {
  const res = await api.post<ApiResponse<CompensationTask>>(
    `/api/ext/billingguard/compensation-tasks/${id}/execute`,
    payload
  )
  return res.data
}

export async function runBillingGuardAudit(): Promise<ApiResponse<AuditResult>> {
  const res = await api.post<ApiResponse<AuditResult>>(
    '/api/ext/billingguard/audit/run'
  )
  return res.data
}
