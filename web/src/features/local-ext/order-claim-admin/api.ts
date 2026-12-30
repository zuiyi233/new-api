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
  GetOrderClaimsAdminParams,
  OrderClaimAdmin,
  OrderClaimReviewResult,
  ReviewClaimPayload,
  SubscriptionPlanDTO,
} from './types'

export async function getAllClaims(
  params: GetOrderClaimsAdminParams = {}
): Promise<ApiResponse<{ items: OrderClaimAdmin[]; total: number }>> {
  const { p = 1, page_size = 10, ...filters } = params
  const searchParams = new URLSearchParams()
  searchParams.set('p', String(p))
  searchParams.set('page_size', String(page_size))

  Object.entries(filters).forEach(([key, value]) => {
    if (value !== undefined && value !== '' && value !== null) {
      searchParams.set(key, String(value))
    }
  })

  const res = await api.get(
    `/api/order-claim/admin/?${searchParams.toString()}`
  )
  return res.data
}

export async function searchAllClaims(
  keyword: string,
  p = 1,
  page_size = 10
): Promise<ApiResponse<{ items: OrderClaimAdmin[]; total: number }>> {
  return getAllClaims({
    keyword,
    p,
    page_size,
  })
}

export async function getClaimById(
  id: number
): Promise<ApiResponse<OrderClaimAdmin>> {
  const res = await api.get(`/api/order-claim/admin/${id}`)
  return res.data
}

export async function reviewClaim(
  id: number,
  payload: ReviewClaimPayload
): Promise<ApiResponse<OrderClaimReviewResult>> {
  // Backend OrderClaimReviewInput currently declares no json tags; send both
  // snake_case (API contract) and camelCase aliases so values are decoded.
  const body = {
    ...payload,
    reviewNote: payload.review_note,
    grantType: payload.grant_type,
    planId: payload.plan_id,
    expiresAt: payload.expires_at,
    maxUses: payload.max_uses,
    grantName: payload.grant_name,
    grantNote: payload.grant_note,
  }
  const res = await api.post(`/api/order-claim/admin/${id}/review`, body)
  return res.data
}

export async function getAdminSubscriptionPlans(): Promise<
  ApiResponse<SubscriptionPlanDTO[]>
> {
  const res = await api.get('/api/subscription/admin/plans')
  return res.data
}
