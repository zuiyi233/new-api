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
export type CompensationStatus =
  | 'unverified_candidate'
  | 'confirmed'
  | 'executing'
  | 'executed'
  | 'dismissed'
  | 'failed'
  | 'unknown'

export interface CompensationEvidence {
  error_log_id?: number
  log_created_at?: number
  request_id?: string
  user_id?: number
  token_id?: number
  model_name?: string
  channel_id?: number
  error_code?: string
  error_type?: string
  status_code?: number
  request_path?: string
  empty_failure?: boolean
  message_excerpt?: string
  other_parse_error?: string
  review_warning?: string
}

export interface CompensationTask {
  id: number
  request_id: string
  user_id: number
  token_id: number
  error_log_id: number
  status: CompensationStatus | string
  amount: number
  reason: string
  evidence: string
  notes: string
  created_at: number
  updated_at: number
  executed_at: number
  executed_by: number
  last_error: string
}

export interface CompensationTaskList {
  items: CompensationTask[]
  total: number
  page: number
  page_size: number
}

export interface AuditResult {
  created_count: number
  scanned: number
}

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export const COMPENSATION_STATUSES: Array<{
  value: CompensationStatus
  labelKey: string
  variant: 'success' | 'danger' | 'warning' | 'neutral' | 'info'
}> = [
  {
    value: 'unverified_candidate',
    labelKey: 'Unverified candidate',
    variant: 'warning',
  },
  { value: 'confirmed', labelKey: 'Confirmed', variant: 'info' },
  { value: 'executing', labelKey: 'Executing', variant: 'warning' },
  { value: 'executed', labelKey: 'Executed', variant: 'success' },
  { value: 'dismissed', labelKey: 'Dismissed', variant: 'neutral' },
  { value: 'failed', labelKey: 'Failed', variant: 'danger' },
  { value: 'unknown', labelKey: 'Unknown (manual check)', variant: 'danger' },
]
