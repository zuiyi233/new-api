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
// ============================================================================
// Profile Type Definitions
// ============================================================================

/**
 * Generic API response
 */
export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

/**
 * User profile data
 */
export interface UserProfile {
  /** User ID */
  id: number
  /** Username */
  username: string
  /** Display name */
  display_name: string
  /** User role (1=普通用户, 10=管理员, 100=超级管理员) */
  role: number
  /** Email address */
  email?: string
  /** User group */
  group: string
  /** Current quota balance */
  quota: number
  /** Total used quota */
  used_quota: number
  /** Total request count */
  request_count: number
  /** Account status (1=启用, 2=禁用, 3=待审核, 4=已删除) */
  status: number
  /** Access token (system token) */
  access_token?: string
  /** Affiliate code */
  aff_code?: string
  /** Number of successful affiliate invites */
  aff_count: number
  /** Affiliate quota (pending rewards) */
  aff_quota: number
  /** Total affiliate quota earned (historical) */
  aff_history_quota: number
  /** Invite user ID */
  invite_user_id?: number
  /** Account creation timestamp */
  created_time: number
  /** User settings (JSON string) */
  setting?: string
  /** WeChat ID (OAuth) */
  wechat_id?: string
  /** GitHub ID (OAuth) */
  github_id?: string
  /** Discord ID (OAuth) */
  discord_id?: string
  /** OIDC ID (OAuth) */
  oidc_id?: string
  /** Telegram ID (OAuth) */
  telegram_id?: string
  /** LinuxDO ID (OAuth) */
  linux_do_id?: string
}

/**
 * Notification type
 */
export type NotifyType = 'email' | 'webhook' | 'bark' | 'gotify'

/**
 * Parsed user settings
 */
export interface UserSettings {
  /** Notification type */
  notify_type?: NotifyType
  /** Quota warning threshold in quota units; 0 or absent uses the site default */
  quota_warning_threshold?: number
  /** Receive low balance reminders; absent means on */
  quota_warning_enabled?: boolean
  /** Webhook URL */
  webhook_url?: string
  /** Webhook secret */
  webhook_secret?: string
  /** Notification email */
  notification_email?: string
  /** Bark URL */
  bark_url?: string
  /** Gotify server URL */
  gotify_url?: string
  /** Gotify application token */
  gotify_token?: string
  /** Gotify message priority (0-10) */
  gotify_priority?: number
  /** Accept unset model ratio model */
  accept_unset_model_ratio_model?: boolean
  /** Record IP log */
  record_ip_log?: boolean
  /** Receive upstream model update notifications (admin only) */
  upstream_model_update_notify_enabled?: boolean
  /** Receive channel notifications (admin only); absent means on for root only */
  channel_notify_enabled?: boolean
  /** Preferred interface/API response language */
  language?: string
}

/**
 * User update request
 */
export interface UpdateUserRequest {
  display_name?: string
  password?: string
  original_password?: string
}

/**
 * User settings update request
 */
export interface UpdateUserSettingsRequest {
  notify_type?: string
  quota_warning_threshold?: number
  quota_warning_enabled?: boolean
  webhook_url?: string
  webhook_secret?: string
  notification_email?: string
  bark_url?: string
  gotify_url?: string
  gotify_token?: string
  gotify_priority?: number
  accept_unset_model_ratio_model?: boolean
  record_ip_log?: boolean
  upstream_model_update_notify_enabled?: boolean
  channel_notify_enabled?: boolean
}

/**
 * Account deletion request
 */
export interface DeleteAccountRequest {
  password?: string
}

/**
 * Account binding item
 */
export interface BindingItem {
  id: string
  label: string
  icon: React.ElementType
  value?: string
  isBound: boolean
  isEnabled: boolean
  onBind: () => void
}

/**
 * Two-Factor Authentication Status
 */
export interface TwoFAStatus {
  enabled: boolean
  locked: boolean
  backup_codes_remaining: number
}

/**
 * Two-Factor Authentication Setup Data
 */
export interface TwoFASetupData {
  secret: string
  qr_code_data: string
  backup_codes: string[]
}

// ============================================================================
// Checkin Type Definitions
// ============================================================================

/**
 * Checkin record for a specific date
 */
export interface CheckinRecord {
  /** Check-in date (YYYY-MM-DD) */
  checkin_date: string
  /** Quota awarded for this check-in */
  quota_awarded: number
  /** Check-in tier for this day */
  checkin_tier: string
  /** Net consumed quota used to unlock this check-in */
  today_consumed_quota: number
  /** Whether this date was recovered by a makeup card */
  is_makeup?: boolean
  /** Whether the soft pity top reward was triggered */
  soft_pity_hit: boolean
  /** Miss count before this check-in */
  soft_pity_miss_count_before: number
  /** Probability used for this check-in in basis points */
  soft_pity_probability_bps: number
}

/**
 * Checkin statistics
 */
export interface CheckinStats {
  /** Whether user has checked in today */
  checked_in_today: boolean
  /** Total number of check-ins */
  total_checkins: number
  /** Total quota earned from check-ins */
  total_quota: number
  /** Total quota earned from daily check-ins only */
  total_daily_quota: number
  /** Total quota earned from milestone rewards */
  total_milestone_quota: number
  /** Current month check-in count */
  checkin_count: number
  /** Check-in records for the queried month */
  records: CheckinRecord[]
  /** Current consecutive valid check-in streak */
  current_streak_days: number
  /** Historical max consecutive valid check-in streak */
  max_streak_days: number
  /** Whether wheel is permanently unlocked */
  wheel_unlocked: boolean
  /** Streak target for wheel unlock */
  wheel_unlock_streak_days: number
}

export interface CheckinMilestoneRewardSummary {
  milestone_days: number
  period_start_date: string
  period_end_date: string
  consumed_quota: number
  reward_ratio: number
  reward_quota: number
  created_at: number
}

export interface CheckinMilestoneRule {
  days: number
  reward_ratio: number
  reward_cap_quota: number
}

export interface CheckinProgress {
  current_streak_days: number
  max_streak_days: number
  wheel_unlocked: boolean
  wheel_unlock_streak_days: number
  soft_pity_miss_count: number
  soft_pity_next_probability: number
  next_milestone_days: number
  next_milestone_reward_ratio: number
  next_milestone_reward_cap_quota: number
  next_milestone_consumed_quota: number
  next_milestone_estimated_reward: number
  milestone_rules: CheckinMilestoneRule[]
  total_milestone_reward_quota: number
  recent_milestone_rewards: CheckinMilestoneRewardSummary[]
}

export interface CheckinMakeupStatus {
  enabled: boolean
  available_cards: number
  max_backfill_days: number
}

/**
 * Check-in status response
 */
export interface CheckinStatusResponse {
  /** Whether check-in feature is enabled */
  enabled: boolean
  /** Check-in statistics */
  stats: CheckinStats
  /** Check-in progress and soft pity state */
  progress: CheckinProgress
  /** Makeup card status */
  makeup?: CheckinMakeupStatus
}

/**
 * Check-in action response
 */
export interface CheckinResponse {
  /** Quota awarded for this check-in */
  quota_awarded: number
  /** Check-in date */
  checkin_date: string
  /** Check-in tier */
  checkin_tier: string
  /** Whether this action was a makeup check-in */
  is_makeup?: boolean
  /** Whether soft pity hit */
  soft_pity_hit: boolean
  /** Current streak days after check-in */
  current_streak_days: number
  /** Whether wheel is unlocked */
  wheel_unlocked: boolean
  /** Whether wheel became unlocked just now */
  wheel_unlocked_just_now: boolean
  /** Soft pity miss count after check-in */
  soft_pity_miss_count: number
  /** Next soft pity probability */
  soft_pity_next_probability: number
  /** Optional milestone reward triggered today */
  milestone_reward?: CheckinMilestoneRewardSummary
}
