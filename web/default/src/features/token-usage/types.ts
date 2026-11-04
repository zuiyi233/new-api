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
// Types mirroring the token-usage aggregate response from
// /api/log/token-usage (admin) and /api/log/self/token-usage (user).

export type TokenUsageGranularity = 'hour' | 'day' | 'week' | 'month'

export interface TokenUsageTotals {
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  requests: number
  quota: number
}

export interface TokenUsageSeriesPoint extends TokenUsageTotals {
  /** Unix timestamp (seconds) of the bucket start. */
  bucket: number
}

export interface TokenUsageChannelRow extends TokenUsageTotals {
  channel_id: number
  channel_name: string
}

export interface TokenUsageModelRow extends TokenUsageTotals {
  model_name: string
}

export interface TokenUsageData {
  start_timestamp: number
  end_timestamp: number
  granularity: TokenUsageGranularity
  totals: TokenUsageTotals
  series: TokenUsageSeriesPoint[]
  channels: TokenUsageChannelRow[]
  models: TokenUsageModelRow[]
}

export interface TokenUsageResponse {
  success: boolean
  message?: string
  data?: TokenUsageData
}

export interface TokenUsageQueryParams {
  start_timestamp: number
  end_timestamp: number
  granularity: TokenUsageGranularity
  tz_offset: number
  /** Admin drill-down: restrict the aggregate to one channel. */
  channel?: number
  /** Drill-down: restrict the aggregate to one model. */
  model_name?: string
}

/** Normalized row shape shared by the channel and model breakdown tables. */
export interface TokenUsageBreakdownRow extends TokenUsageTotals {
  /** Stable row identity: String(channel_id) or model_name. */
  key: string
  name: string
}
