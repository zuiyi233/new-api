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

export const subscriptionCodeSchema = z.object({
  id: z.number(),
  name: z.string(),
  code: z.string(),
  status: z.number(),
  plan_id: z.number(),
  batch_no: z.string(),
  campaign_name: z.string(),
  channel: z.string(),
  source_platform: z.string(),
  external_order_no: z.string(),
  max_uses: z.number(),
  used_count: z.number(),
  expires_at: z.number(),
  created_at: z.number(),
  created_by: z.number(),
})

export type SubscriptionCode = z.infer<typeof subscriptionCodeSchema>

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface GetSubscriptionCodesParams {
  p?: number
  page_size?: number
  keyword?: string
  status?: string
  plan_id?: string
  availability?: string
  batch_no?: string
  campaign_name?: string
  channel?: string
  source_platform?: string
  external_order_no?: string
  created_by?: string
  created_from?: number
  created_to?: number
}

export interface GetSubscriptionCodesResponse {
  success: boolean
  message?: string
  data?: {
    items: SubscriptionCode[]
    total: number
    page: number
    page_size: number
  }
}

export interface SubscriptionCodeFormData {
  id?: number
  name: string
  code?: string
  status?: number
  plan_id?: number
  batch_no?: string
  campaign_name?: string
  channel?: string
  source_platform?: string
  external_order_no?: string
  max_uses?: number
  expires_at?: number
  count?: number
}

export interface SubscriptionCodeBatchSummary {
  batch_no: string
  campaign_name: string
  channel: string
  source_platform: string
  external_order_no: string
  total_count: number
  used_count: number
  enabled_count: number
  disabled_count: number
  expired_count: number
  created_at: number
}

export interface SubscriptionCodeUsage {
  id: number
  code_id: number
  code: string
  user_id: number
  used_at: number
}

export interface SubscriptionCodeImportPayload {
  file_name: string
  csv_content: string
}

export type SubscriptionCodesDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'view'
  | 'import'
  | 'history'
  | 'batchSummary'
  | 'usage'
