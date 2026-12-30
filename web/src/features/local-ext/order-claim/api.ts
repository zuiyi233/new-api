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
  ClaimOrderParams,
  GetOrderClaimsParams,
  OrderClaim,
} from './types'

export async function claimOrder(
  params: ClaimOrderParams
): Promise<ApiResponse<OrderClaim>> {
  const { turnstile, ...body } = params
  const searchParams = new URLSearchParams()
  if (turnstile) {
    searchParams.set('turnstile', turnstile)
  }
  const query = searchParams.toString()
  const url = query
    ? `/api/order-claim/self?${query}`
    : '/api/order-claim/self'
  const res = await api.post(url, body)
  return res.data
}

export async function getMyClaims(
  params: GetOrderClaimsParams = {}
): Promise<ApiResponse<{ items: OrderClaim[]; total: number }>> {
  const { p = 1, page_size = 10, ...filters } = params
  const searchParams = new URLSearchParams()
  searchParams.set('p', String(p))
  searchParams.set('page_size', String(page_size))

  Object.entries(filters).forEach(([key, value]) => {
    if (value !== undefined && value !== '' && value !== null) {
      searchParams.set(key, String(value))
    }
  })

  const res = await api.get(`/api/order-claim/self?${searchParams.toString()}`)
  return res.data
}
