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

interface ApiResponse<T> {
  success: boolean
  message?: string
  data?: T
}

export interface RegistrationCodeRequiredData {
  registration_code_required: boolean
}

export async function getRegistrationCodeRequired(): Promise<boolean> {
  const res = await api.get<ApiResponse<RegistrationCodeRequiredData>>(
    '/api/registration-code/required'
  )
  return Boolean(res.data?.data?.registration_code_required)
}

export async function updateRegistrationCodeRequired(
  required: boolean
): Promise<ApiResponse<RegistrationCodeRequiredData>> {
  const res = await api.put<ApiResponse<RegistrationCodeRequiredData>>(
    '/api/code-center/registration-code-required',
    { registration_code_required: required }
  )
  return res.data
}
