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

export interface LotteryPrize {
  id: string
  name: string
  min_quota: number
  max_quota: number
  weight: number
  color: string
  icon: string
  is_grand_prize: boolean
}

export interface LotteryTypeInfo {
  type: string
  name: string
  description: string
  icon: string
  enabled: boolean
  unlock_mode: string
  unlock_value: number
  unlock_current_value: number
  daily_limit: number
  prizes: LotteryPrize[]
  is_unlocked: boolean
  lock_reason?: string
  remaining: number
  is_time_limited: boolean
  start_time: number
  end_time: number
}

export interface LotteryStatusData {
  enabled: boolean
  types: LotteryTypeInfo[]
  total_plays: number
  total_quota: number
  checkin_tier?: string
  checkin_eligible?: boolean
  checkin_lock_reason?: string
}

export interface LotteryPlayResult {
  success: boolean
  prize: LotteryPrize | null
  quota_awarded: number
  current_quota: number
  remaining: number
  checkin_tier?: string
}

export interface LotteryRecord {
  id: number
  user_id: number
  lottery_type: string
  prize_id: string
  quota_awarded: number
  created_at: number
}

export interface LotteryHistoryData {
  records: LotteryRecord[]
  total: number
  page: number
  page_size: number
}

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export async function getLotteryStatus(): Promise<
  ApiResponse<LotteryStatusData>
> {
  const res = await api.get('/api/user/lottery/status')
  return res.data
}

export async function playLottery(
  type: string,
  turnstileToken?: string
): Promise<ApiResponse<LotteryPlayResult>> {
  const url = turnstileToken
    ? `/api/user/lottery/play/${type}?turnstile=${encodeURIComponent(turnstileToken)}`
    : `/api/user/lottery/play/${type}`
  const res = await api.post(url)
  return res.data
}

export async function getLotteryHistory(params?: {
  type?: string
  page?: number
  page_size?: number
}): Promise<ApiResponse<LotteryHistoryData>> {
  const searchParams = new URLSearchParams()
  if (params?.type) searchParams.set('type', params.type)
  if (params?.page) searchParams.set('page', String(params.page))
  if (params?.page_size) searchParams.set('page_size', String(params.page_size))
  const query = searchParams.toString()
  const res = await api.get(
    `/api/user/lottery/history${query ? `?${query}` : ''}`
  )
  return res.data
}
