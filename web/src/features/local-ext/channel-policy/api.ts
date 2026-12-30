import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export type ChannelScheduleWindow = {
  days: number[]
  start: string
  end: string
}

export type ChannelSchedule = {
  enabled: boolean
  timezone: string
  windows: ChannelScheduleWindow[]
}

export type ChannelPolicyPayload = {
  channel_id: number
  schedule: ChannelSchedule
  peak_skip_models: string[]
  cooldown_seconds: number | null
  disable_auto_ban_on_429: boolean
  egress_mode: 'default' | 'fixed' | 'pool'
  egress_ids: string[]
  egress_strategy: string
  egress_sticky_key: string
  egress_failover_enabled: boolean
  egress_required: boolean
  max_concurrency: number
  concurrency_queue_wait_ms: number
  completion_sensitive_check_enabled: boolean
  multi_key_egress_id: string
  multi_key_switch_cooldown_seconds: number
  multi_key_per_key_limit_per_minute: number
  updated_at: number
}

type PolicyResponse = {
  success: boolean
  message?: string
  data?: ChannelPolicyPayload
}

export async function getChannelPolicy(
  channelId: number
): Promise<ChannelPolicyPayload> {
  const res = await api.get<PolicyResponse>(
    `/api/ext/channel-policy/${channelId}`
  )
  return requireServerSuccess(res.data).data as ChannelPolicyPayload
}

export async function updateChannelPolicy(
  channelId: number,
  payload: ChannelPolicyPayload
): Promise<ChannelPolicyPayload> {
  const res = await api.put<PolicyResponse>(
    `/api/ext/channel-policy/${channelId}`,
    payload
  )
  return requireServerSuccess(res.data).data as ChannelPolicyPayload
}
