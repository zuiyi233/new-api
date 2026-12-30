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
export interface CodeCenterCodeStats {
  total: number
  enabled: number
  disabled: number
  used: number
  expired: number
}

export interface CodeCenterOrderClaimStats {
  total: number
  pending_review: number
  approved: number
  rejected: number
}

export interface CodeCenterPublicationStats {
  total: number
  pending_delivery: number
  published: number
  delivered: number
  claimed: number
  used: number
  revoked: number
}

export interface CodeCenterStats {
  registration_codes: CodeCenterCodeStats
  subscription_codes: CodeCenterCodeStats
  redemptions: CodeCenterCodeStats
  order_claims: CodeCenterOrderClaimStats
  publications: CodeCenterPublicationStats
}

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface CodeOperationLog {
  id: number
  code_type: string
  operation_type: string
  operator_id: number
  operator_name?: string
  file_name: string
  batch_no: string
  target_summary: string
  filters: string
  total_count: number
  success_count: number
  failed_count: number
  notes: string
  error_details: string
  created_at: number
}

export interface GetOperationHistoryParams {
  p?: number
  page_size?: number
  code_type?: string
  keyword?: string
  operation_type?: string
  result?: string
  batch_no?: string
  operator_id?: string
  created_from?: number
  created_to?: number
}

export interface OperationHistoryPage {
  items: CodeOperationLog[]
  total: number
  page: number
  page_size: number
}

export interface CodeOperationExportPayload {
  code_type: string
  file_name: string
  batch_no: string
  total_count: number
  success_count: number
  failed_count: number
  target_summary: string
  filters: string
  notes: string
}
