/*
Copyright (C) 2023-2026 QuantumNous
*/
export type BillingSettleAlertStatus =
  | 'abandoned'
  | 'pending'
  | 'funding_done'
  | 'done'
  | string

export interface BillingSettleAlert {
  id: number
  task_id: string
  user_id: number
  channel_id: number
  platform: string
  action: string
  status: string
  quota: number
  created_at: number
  billing_settle_status: BillingSettleAlertStatus
  billing_pre_consumed: number
  billing_settle_quota: number
  billing_settle_attempts: number
  billing_settle_next_at: number
  billing_settle_last_err: string
  billing_source?: string
  subscription_id?: number
  token_id?: number
}

export interface GetBillingSettleAlertsParams {
  page?: number
  page_size?: number
  status?: 'abandoned' | 'pending' | 'all'
}

export interface GetBillingSettleAlertsResponse {
  success: boolean
  message?: string
  data?: {
    page: number
    page_size: number
    total: number
    items: BillingSettleAlert[]
    abandoned_count: number
    pending_count: number
    status_filter: string
    scan_window_days: number
    /** Why empty is normal: only async task insert+settle-fail paths create rows. */
    trigger_hint?: string
  }
}
