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
import { z } from 'zod'

export const redemptionSchema = z.object({
  id: z.number(),
  user_id: z.number(),
  name: z.string(),
  key: z.string(),
  status: z.number(),
  quota: z.number(),
  created_time: z.number(),
  redeemed_time: z.number(),
  expired_time: z.number(),
  used_user_id: z.number(),
  benefit_type: z.string().default('quota'),
  concurrency_mode: z.string().default(''),
  concurrency_value: z.number().default(0),
  benefit_expires_at: z.number().default(0),
  batch_no: z.string().default(''),
  campaign_name: z.string().default(''),
  channel: z.string().default(''),
  source_platform: z.string().default(''),
  external_order_no: z.string().default(''),
  notes: z.string().default(''),
})

export type Redemption = z.infer<typeof redemptionSchema>
export type RedemptionView = Redemption

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface GetRedemptionsParams {
  p?: number
  page_size?: number
  keyword?: string
  status?: string
  availability?: string
  benefit_type?: string
  batch_no?: string
  campaign_name?: string
  channel?: string
  source_platform?: string
  external_order_no?: string
  created_by?: string
  created_from?: number
  created_to?: number
}

export interface GetRedemptionsResponse {
  success: boolean
  message?: string
  data?: {
    items: Redemption[]
    total: number
    page: number
    page_size: number
  }
}

export type SearchRedemptionsParams = GetRedemptionsParams

export interface RedemptionFormData {
  id?: number
  name: string
  quota: number
  expired_time: number
  count?: number
  status?: number
  benefit_type?: string
  concurrency_mode?: string
  concurrency_value?: number
  benefit_expires_at?: number
  key?: string
  batch_no?: string
  campaign_name?: string
  channel?: string
  source_platform?: string
  external_order_no?: string
  notes?: string
}

export interface RedemptionBatchSummary {
  batch_no: string
  total_count: number
  available_count: number
  enabled_count: number
  disabled_count: number
  used_count: number
  exhausted_count: number
  expired_count: number
  latest_created_at: number
}

export interface RedemptionImportPayload {
  file_name: string
  csv_content: string
}

export type RedemptionsDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'view'
  | 'import'
  | 'batchSummary'
