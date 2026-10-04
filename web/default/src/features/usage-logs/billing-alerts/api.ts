/*
Copyright (C) 2023-2026 QuantumNous
*/
import { api } from '@/lib/api'
import type {
  BillingSettleAlert,
  GetBillingSettleAlertsParams,
  GetBillingSettleAlertsResponse,
} from './types'

export async function getBillingSettleAlerts(
  params: GetBillingSettleAlertsParams = {}
): Promise<GetBillingSettleAlertsResponse> {
  const search = new URLSearchParams()
  search.set('page', String(params.page ?? 1))
  search.set('page_size', String(params.page_size ?? 20))
  search.set('status', params.status ?? 'abandoned')
  const res = await api.get(
    `/api/task/billing-settle-alerts/?${search.toString()}`
  )
  return res.data
}

export async function retryBillingSettleAlert(
  id: number
): Promise<{ success: boolean; message?: string; data?: BillingSettleAlert }> {
  const res = await api.post(`/api/task/billing-settle-alerts/${id}/retry`)
  return res.data
}

export async function ackBillingSettleAlert(
  id: number,
  note?: string
): Promise<{ success: boolean; message?: string; data?: BillingSettleAlert }> {
  const res = await api.post(`/api/task/billing-settle-alerts/${id}/ack`, {
    note: note ?? '',
  })
  return res.data
}
