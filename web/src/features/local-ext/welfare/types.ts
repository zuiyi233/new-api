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
export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface CheckinRewardBand {
  min_quota: number
  max_quota: number
  weight: number
}

export interface CheckinTierPolicy {
  tier: string
  tier_name: string
  enabled: boolean
  min_balance_quota: number
  max_balance_quota: number
  min_consume_quota: number
  max_consume_quota: number
  reward_mode: string
  reward_min_quota: number
  reward_max_quota: number
  reward_bands: CheckinRewardBand[]
  reward_min_ratio: number
  reward_max_ratio: number
  reward_cap_quota: number
  eligible: boolean
}

export interface CheckinEligibility {
  can_checkin: boolean
  current_quota: number
  today_consumed_quota: number
  current_eligibility_quota: number
  current_tier: string
  current_tier_name: string
  current_tier_max_balance_quota: number
  current_tier_max_consume_quota: number
  reward_min_quota: number
  reward_max_quota: number
  next_tier: string
  next_tier_name: string
  next_tier_min_balance_quota: number
  next_tier_min_consume_quota: number
  weekly_reward_cap_quota: number
  weekly_reward_awarded_quota: number
  weekly_reward_remaining_quota: number
  daily_reward_budget_ratio: number
  daily_reward_budget_quota: number
  daily_reward_awarded_quota: number
  daily_reward_remaining_quota: number
  lock_reason: string
}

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
  weekly_quota_awarded?: number
  weekly_reward_cap_quota?: number
  weekly_reward_remaining_quota?: number
  daily_reward_budget_ratio?: number
  daily_reward_budget_quota?: number
  daily_reward_awarded_quota?: number
  daily_reward_remaining_quota?: number
  week_start_date?: string
  week_end_date?: string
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

export interface CheckinStatusResponse {
  /** Whether check-in feature is enabled */
  enabled: boolean
  /** Check-in statistics */
  stats: CheckinStats
  /** Check-in progress and soft pity state */
  progress: CheckinProgress
  /** Makeup card status */
  makeup?: CheckinMakeupStatus
  /** Configured tier policies and current eligibility (extended backend fields) */
  tiers?: CheckinTierPolicy[]
  eligibility?: CheckinEligibility
  /** Cooldown before the next check-in is allowed (extended backend fields) */
  remaining_cooldown_seconds?: number
  next_checkin_at?: number
}

export interface CheckinResponse {
  /** Quota awarded for this check-in */
  quota_awarded: number
  /** Check-in date */
  checkin_date: string
  /** Check-in tier */
  checkin_tier?: string
  /** Whether this action was a makeup check-in */
  is_makeup?: boolean
  /** Whether soft pity hit */
  soft_pity_hit?: boolean
  /** Current streak days after check-in */
  current_streak_days?: number
  /** Whether wheel is unlocked */
  wheel_unlocked?: boolean
  /** Whether wheel became unlocked just now */
  wheel_unlocked_just_now?: boolean
  /** Soft pity miss count after check-in */
  soft_pity_miss_count?: number
  /** Next soft pity probability */
  soft_pity_next_probability?: number
  /** Optional milestone reward triggered today */
  milestone_reward?: CheckinMilestoneRewardSummary
  /** Current quota after the action */
  current_quota?: number
}
