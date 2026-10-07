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
import type { ApiResponse, PasskeyOptionsPayload, PasskeyStatus } from './types'

export async function getPasskeyStatus(): Promise<ApiResponse<PasskeyStatus>> {
  const res = await api.get<ApiResponse<PasskeyStatus>>('/api/user/passkey')
  return res.data
}

export async function beginPasskeyRegistration(): Promise<
  ApiResponse<PasskeyOptionsPayload>
> {
  const res = await api.post<ApiResponse<PasskeyOptionsPayload>>(
    '/api/user/passkey/register/begin'
  )
  return res.data
}

export async function finishPasskeyRegistration(
  payload: Record<string, unknown>
): Promise<ApiResponse> {
  const res = await api.post<ApiResponse>(
    '/api/user/passkey/register/finish',
    payload
  )
  return res.data
}

export async function deletePasskey(): Promise<ApiResponse> {
  const res = await api.delete<ApiResponse>('/api/user/passkey')
  return res.data
}

export async function beginPasskeyLogin(): Promise<
  ApiResponse<PasskeyOptionsPayload>
> {
  const res = await api.post<ApiResponse<PasskeyOptionsPayload>>(
    '/api/user/passkey/login/begin'
  )
  return res.data
}

export async function finishPasskeyLogin(
  payload: Record<string, unknown>
): Promise<ApiResponse> {
  const res = await api.post<ApiResponse>(
    '/api/user/passkey/login/finish',
    payload
  )
  return res.data
}

export async function beginPasskeyVerification(options?: {
  scope?: string
  context?: Record<string, unknown>
}): Promise<ApiResponse<PasskeyOptionsPayload>> {
  // LOCAL-ADAPT: step-up passkey 验证必须携带目标操作的 scope/context，
  // 后端据此签发绑定该操作的 proof（见 controller/passkey.go PasskeyVerifyBegin）。
  const res = await api.post<ApiResponse<PasskeyOptionsPayload>>(
    '/api/user/passkey/verify/begin',
    options ?? {}
  )
  return res.data
}

export async function finishPasskeyVerification(
  payload: Record<string, unknown>
): Promise<
  ApiResponse<{
    proof_token?: string
    expires_at?: number
    method?: string
    scope?: string
  }>
> {
  // LOCAL-ADAPT: step-up passkey 完成即签发票据（后端不再走 /api/verify）。
  const res = await api.post<
    ApiResponse<{
      proof_token?: string
      expires_at?: number
      method?: string
      scope?: string
    }>
  >('/api/user/passkey/verify/finish', payload)
  return res.data
}
