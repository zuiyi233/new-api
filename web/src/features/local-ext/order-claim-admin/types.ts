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
export interface OrderClaimAdmin {
  id: number
  user_id: number
  source_platform: string
  external_order_no: string
  buyer_contact: string
  claimed_product: string
  claim_note?: string
  claim_status: 'pending_review' | 'approved' | 'rejected' | string
  review_note?: string
  reviewed_at?: number
  grant_type?:
    | 'subscription'
    | 'subscription_code'
    | 'registration_code'
    | 'redemption'
    | string
  granted_code?: string
  granted_plan_id?: number
  granted_quota?: number
  granted_redemption_id?: number
  granted_registration_code_id?: number
  granted_subscription_code_id?: number
  granted_subscription_id?: number
  proof_images?: string[]
  created_at: number
  updated_at?: number
  reviewer_id?: number
  user_name?: string
}

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface GetOrderClaimsAdminParams {
  p?: number
  page_size?: number
  keyword?: string
  claim_status?: string
  source_platform?: string
  claimed_product?: string
  user_id?: number
  reviewer_id?: number
}

export type OrderClaimAction = 'approve' | 'reject'
export type OrderClaimGrantType =
  | 'subscription'
  | 'subscription_code'
  | 'registration_code'
  | 'redemption'

export interface ReviewClaimPayload {
  action: OrderClaimAction
  review_note?: string
  grant_type?: OrderClaimGrantType | ''
  plan_id?: number
  quota?: number
  expires_at?: number
  max_uses?: number
  grant_name?: string
  grant_note?: string
}

export interface OrderClaimReviewResult {
  claim: OrderClaimAdmin
  message: string
  generated_code?: string
  generated_code_type?: string
  subscription?: {
    subscription_id: number
    plan_id: number
    plan_title: string
    start_time: number
    end_time: number
    status: string
    source: string
  }
}

export interface SubscriptionPlanDTO {
  plan: {
    id: number
    title: string
    enabled: boolean
  }
}
