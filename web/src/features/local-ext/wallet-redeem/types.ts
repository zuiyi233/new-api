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
export interface RedeemCodeConcurrencyResult {
  mode: string
  value: number
  effective_limit?: number
  global_default?: number
  user_override?: number | null
  code_stack_total?: number
  code_override_value?: number
  expires_at?: number
}

export interface RedeemCodeSubscriptionResult {
  subscription_id: number
  plan_id: number
  plan_title: string
  start_time: number
  end_time: number
  status: string
  source: string
}

export interface RedeemCodeResult {
  code_type: string
  action: string
  message: string
  quota?: number
  makeup_cards?: number
  concurrency?: RedeemCodeConcurrencyResult
  subscription?: RedeemCodeSubscriptionResult
}

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}
