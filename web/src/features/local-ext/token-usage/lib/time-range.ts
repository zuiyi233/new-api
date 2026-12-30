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
import dayjs from '@/lib/dayjs'

import type { TokenUsageGranularity } from '../types'

export type UsageTimeRangePreset =
  | 'today'
  | 'yesterday'
  | 'last7days'
  | 'last30days'
  | 'custom'

export interface UsageTimeRange {
  start_timestamp: number
  end_timestamp: number
}

// labelKey values are consumed via t(option.labelKey); they are registered in
// src/i18n/static-keys.ts so the key scan does not miss them.
export const USAGE_TIME_RANGE_PRESETS = [
  { value: 'today', labelKey: 'Today' },
  { value: 'yesterday', labelKey: 'Yesterday' },
  { value: 'last7days', labelKey: 'Last 7 Days' },
  { value: 'last30days', labelKey: 'Last 30 Days' },
] as const

export const USAGE_GRANULARITY_OPTIONS = [
  { value: 'hour', labelKey: 'Hour' },
  { value: 'day', labelKey: 'Day' },
  { value: 'week', labelKey: 'Week' },
  { value: 'month', labelKey: 'Month' },
] as const satisfies readonly {
  value: TokenUsageGranularity
  labelKey: string
}[]

/**
 * Local timezone offset in the sign convention the token-usage API expects
 * (east of UTC positive). Per the API contract this is the negated
 * Date#getTimezoneOffset value, whose unit is minutes.
 */
export function getTzOffset(): number {
  return -new Date().getTimezoneOffset()
}

/**
 * Resolve a preset (or custom range) into Unix second timestamps.
 * "Last N days" covers the current day plus the preceding N-1 calendar days.
 * Returns null for a custom range that is not fully picked yet.
 */
export function buildUsageTimeRange(
  preset: UsageTimeRangePreset,
  customStart?: Date,
  customEnd?: Date
): UsageTimeRange | null {
  const now = dayjs()

  switch (preset) {
    case 'today':
      return {
        start_timestamp: now.startOf('day').unix(),
        end_timestamp: now.unix(),
      }
    case 'yesterday': {
      const start = now.subtract(1, 'day').startOf('day')
      return {
        start_timestamp: start.unix(),
        end_timestamp: start.endOf('day').unix(),
      }
    }
    case 'last7days':
      return {
        start_timestamp: now.subtract(6, 'day').startOf('day').unix(),
        end_timestamp: now.unix(),
      }
    case 'last30days':
      return {
        start_timestamp: now.subtract(29, 'day').startOf('day').unix(),
        end_timestamp: now.unix(),
      }
    case 'custom':
      if (!customStart || !customEnd) return null
      return {
        start_timestamp: dayjs(customStart).unix(),
        end_timestamp: dayjs(customEnd).unix(),
      }
  }
}

/** Format a series bucket timestamp for the chart x axis. */
export function formatBucketLabel(
  bucket: number,
  granularity: TokenUsageGranularity
): string {
  const d = dayjs(bucket * 1000)

  switch (granularity) {
    case 'hour':
      return d.format('MM-DD HH:00')
    case 'week':
    case 'day':
      return d.format('MM-DD')
    case 'month':
      return d.format('YYYY-MM')
  }
}
