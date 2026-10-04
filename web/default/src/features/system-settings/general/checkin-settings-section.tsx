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
import { useMemo } from 'react'
import * as z from 'zod'
import { useForm, type Resolver } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { PlusIcon, Trash2Icon } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Progress } from '@/components/ui/progress'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'

const checkinRewardRuleOptions = [
  {
    value: 'highest_eligible',
    labelKey: 'Highest eligible tier',
  },
  {
    value: 'lowest_eligible',
    labelKey: 'Lowest eligible tier',
  },
] as const

type CheckinRewardRule = (typeof checkinRewardRuleOptions)[number]['value']

type RewardBand = {
  min_quota: number
  max_quota: number
  weight: number
}

type CheckinMilestoneReward = {
  days: number
  reward_ratio: number
  reward_cap_quota: number
}

type CheckinMakeupGrantRule = {
  days: number
  count: number
}

type CheckinTierConfig = {
  tier: string
  tier_name: string
  enabled: boolean
  min_balance_quota: number
  max_balance_quota: number
  min_consume_quota: number
  max_consume_quota: number
  reward_mode: 'fixed_quota' | 'consume_rate'
  reward_min_quota: number
  reward_max_quota: number
  reward_bands: RewardBand[]
  reward_min_ratio: number
  reward_max_ratio: number
  reward_cap_quota: number
}

type ParsedConfigResult<T> = {
  value: T | null
  error?: string
}

const DEFAULT_SOFT_PITY_PROBABILITIES = [
  0.05, 0.05, 0.1, 0.15, 0.25, 0.4, 0.6, 0.8, 0.95, 1,
]

const DEFAULT_MILESTONE_REWARDS: CheckinMilestoneReward[] = [
  { days: 7, reward_ratio: 0.01, reward_cap_quota: 5 },
  { days: 14, reward_ratio: 0.01, reward_cap_quota: 10 },
  { days: 30, reward_ratio: 0.03, reward_cap_quota: 30 },
  { days: 60, reward_ratio: 0.05, reward_cap_quota: 50 },
]

const DEFAULT_MAKEUP_GRANT_RULES: CheckinMakeupGrantRule[] = [
  { days: 20, count: 1 },
  { days: 30, count: 2 },
]

const schema = z
  .object({
    enabled: z.boolean(),
    lotteryEnabled: z.boolean(),
    lotteryBasicTierMultiplier: z.coerce.number().gt(0).max(100),
    lotteryMediumTierMultiplier: z.coerce.number().gt(0).max(100),
    lotteryAdvancedTierMultiplier: z.coerce.number().gt(0).max(100),

    entryMinBalanceQuota: z.coerce.number().min(0),
    entryMaxBalanceQuota: z.coerce.number().min(0),
    entryMinConsumeQuota: z.coerce.number().min(0),
    entryMaxConsumeQuota: z.coerce.number().min(0),
    entryMinQuota: z.coerce.number().min(0),
    entryMaxQuota: z.coerce.number().min(0),
    entryRewardBands: z
      .array(
        z.object({
          min_quota: z.coerce.number().min(0),
          max_quota: z.coerce.number().min(0),
          weight: z.coerce.number().int().min(1),
        })
      )
      .min(1)
      .max(20),

    minQuota: z.coerce.number().min(0),
    maxQuota: z.coerce.number().min(0),
    basicMinBalanceQuota: z.coerce.number().min(0),
    basicMaxBalanceQuota: z.coerce.number().min(0),
    basicMinConsumeQuota: z.coerce.number().min(0),
    basicMaxConsumeQuota: z.coerce.number().min(0),
    basicRewardBands: z
      .array(
        z.object({
          min_quota: z.coerce.number().min(0),
          max_quota: z.coerce.number().min(0),
          weight: z.coerce.number().int().min(1),
        })
      )
      .min(1)
      .max(20),

    advancedEnabled: z.boolean(),
    advancedMinBalanceQuota: z.coerce.number().min(0),
    advancedMaxBalanceQuota: z.coerce.number().min(0),
    advancedMinConsumeQuota: z.coerce.number().min(0),
    advancedMaxConsumeQuota: z.coerce.number().min(0),
    advancedMinQuota: z.coerce.number().min(0),
    advancedMaxQuota: z.coerce.number().min(0),
    advancedRewardBands: z
      .array(
        z.object({
          min_quota: z.coerce.number().min(0),
          max_quota: z.coerce.number().min(0),
          weight: z.coerce.number().int().min(1),
        })
      )
      .min(1)
      .max(20),

    minIntervalHours: z.coerce.number().int().min(0),
    weeklyRewardCapQuota: z.coerce.number().min(0),
    dailyRewardBudgetRatio: z.coerce.number().min(0).max(1),
    rewardRule: z.enum(['highest_eligible', 'lowest_eligible']),
    tiers: z.string().trim().min(1),
    softPityProbabilities: z.string().trim().min(1),
    milestoneRewards: z.string().trim().min(1),
    makeupEnabled: z.boolean(),
    makeupGrantIntervalDay: z.coerce.number().int().min(0).max(365),
    makeupGrantCount: z.coerce.number().int().min(0).max(100),
    makeupGrantRules: z.string().trim().min(1),
    makeupMaxBackfillDays: z.coerce.number().int().min(1).max(3650),
  })
  .superRefine((values, ctx) => {
    for (const rule of tierValidationRules) {
      if (!rule.check(values)) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          message: rule.message,
          path: rule.path,
        })
      }
    }

    const softPityResult = parseSoftPityProbabilities(
      values.softPityProbabilities
    )
    if (!softPityResult.value) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message:
          softPityResult.error ??
          'Soft pity probabilities must be a JSON array of 0~1 numbers and the last item must be 1',
        path: ['softPityProbabilities'],
      })
    }

    const milestoneResult = parseMilestoneRewards(values.milestoneRewards)
    if (!milestoneResult.value) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message:
          milestoneResult.error ??
          'Milestone rewards must be a JSON array of ascending day objects',
        path: ['milestoneRewards'],
      })
    }

    const makeupGrantRulesResult = parseMakeupGrantRules(
      values.makeupGrantRules
    )
    if (!makeupGrantRulesResult.value) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message:
          makeupGrantRulesResult.error ??
          'Makeup grant rules must be a JSON array of ascending day objects',
        path: ['makeupGrantRules'],
      })
    }

    const tiersResult = parseCheckinTiers(values.tiers)
    if (!tiersResult.value) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message:
          tiersResult.error ??
          'Check-in tiers must be a valid JSON array with at least one enabled tier',
        path: ['tiers'],
      })
    }
  })

type Values = z.infer<typeof schema>

type TierValidationRule = {
  check: (values: Values) => boolean
  message: string
  path: [string]
}

function createRewardRangeRule(
  tierLabel: string,
  minKey: keyof Values,
  maxKey: keyof Values,
  enabledKey?: keyof Values
): TierValidationRule {
  return {
    check: (values) => {
      if (enabledKey && !values[enabledKey]) return true
      return (values[maxKey] as number) >= (values[minKey] as number)
    },
    message: `${tierLabel} tier max reward must be greater than or equal to min reward`,
    path: [maxKey as string],
  }
}

function createThresholdRangeRule(
  tierLabel: string,
  metricLabel: string,
  minKey: keyof Values,
  maxKey: keyof Values,
  enabledKey?: keyof Values
): TierValidationRule {
  return {
    check: (values) => {
      if (enabledKey && !values[enabledKey]) return true
      const max = values[maxKey] as number
      return max === 0 || max >= (values[minKey] as number)
    },
    message: `${tierLabel} tier max ${metricLabel} must be greater than or equal to min ${metricLabel} (or 0 for unlimited)`,
    path: [maxKey as string],
  }
}

function createThresholdOrderRule(
  tierLabel: string,
  lowerTierLabel: string,
  metricLabel: string,
  tierMinKey: keyof Values,
  lowerMinKey: keyof Values,
  enabledKey?: keyof Values
): TierValidationRule {
  return {
    check: (values) => {
      if (enabledKey && !values[enabledKey]) return true
      return (values[tierMinKey] as number) >= (values[lowerMinKey] as number)
    },
    message: `${tierLabel} tier minimum ${metricLabel} should not be lower than ${lowerTierLabel} tier minimum ${metricLabel}`,
    path: [tierMinKey as string],
  }
}

const tierValidationRules: TierValidationRule[] = [
  createRewardRangeRule('Entry', 'entryMinQuota', 'entryMaxQuota'),
  createThresholdRangeRule(
    'Entry',
    'balance',
    'entryMinBalanceQuota',
    'entryMaxBalanceQuota'
  ),
  createThresholdRangeRule(
    'Entry',
    'daily consumption',
    'entryMinConsumeQuota',
    'entryMaxConsumeQuota'
  ),
  createRewardRangeRule('Basic', 'minQuota', 'maxQuota'),
  createThresholdRangeRule(
    'Basic',
    'balance',
    'basicMinBalanceQuota',
    'basicMaxBalanceQuota'
  ),
  createThresholdOrderRule(
    'Basic',
    'entry',
    'balance',
    'basicMinBalanceQuota',
    'entryMinBalanceQuota'
  ),
  createThresholdRangeRule(
    'Basic',
    'daily consumption',
    'basicMinConsumeQuota',
    'basicMaxConsumeQuota'
  ),
  createThresholdOrderRule(
    'Basic',
    'entry',
    'daily consumption',
    'basicMinConsumeQuota',
    'entryMinConsumeQuota'
  ),
  createRewardRangeRule(
    'Advanced',
    'advancedMinQuota',
    'advancedMaxQuota',
    'advancedEnabled'
  ),
  createThresholdRangeRule(
    'Advanced',
    'balance',
    'advancedMinBalanceQuota',
    'advancedMaxBalanceQuota',
    'advancedEnabled'
  ),
  createThresholdOrderRule(
    'Advanced',
    'basic',
    'balance',
    'advancedMinBalanceQuota',
    'basicMinBalanceQuota',
    'advancedEnabled'
  ),
  createThresholdRangeRule(
    'Advanced',
    'daily consumption',
    'advancedMinConsumeQuota',
    'advancedMaxConsumeQuota',
    'advancedEnabled'
  ),
  createThresholdOrderRule(
    'Advanced',
    'basic',
    'daily consumption',
    'advancedMinConsumeQuota',
    'basicMinConsumeQuota',
    'advancedEnabled'
  ),
]

type CheckinDefaultValues = {
  enabled: boolean
  lotteryEnabled: boolean
  lotteryBasicTierMultiplier: number
  lotteryMediumTierMultiplier: number
  lotteryAdvancedTierMultiplier: number
  entryMinBalanceQuota: number
  entryMaxBalanceQuota: number
  entryMinConsumeQuota: number
  entryMaxConsumeQuota: number
  entryMinQuota: number
  entryMaxQuota: number
  entryRewardBands: string
  minQuota: number
  maxQuota: number
  basicMinBalanceQuota: number
  basicMaxBalanceQuota: number
  basicMinConsumeQuota: number
  basicMaxConsumeQuota: number
  basicRewardBands: string
  advancedEnabled: boolean
  advancedMinBalanceQuota: number
  advancedMaxBalanceQuota: number
  advancedMinConsumeQuota: number
  advancedMaxConsumeQuota: number
  advancedMinQuota: number
  advancedMaxQuota: number
  advancedRewardBands: string
  minIntervalHours: number
  weeklyRewardCapQuota: number
  dailyRewardBudgetRatio: number
  rewardRule: string
  tiers: string
  softPityProbabilities: string
  milestoneRewards: string
  makeupEnabled: boolean
  makeupGrantIntervalDay: number
  makeupGrantCount: number
  makeupGrantRules: string
  makeupMaxBackfillDays: number
}

const DEFAULT_ENTRY_BANDS: RewardBand[] = [
  { min_quota: 0.01, max_quota: 0.05, weight: 72 },
  { min_quota: 0.05, max_quota: 0.12, weight: 23 },
  { min_quota: 0.12, max_quota: 0.2, weight: 5 },
]

const DEFAULT_BASIC_BANDS: RewardBand[] = [
  { min_quota: 0.05, max_quota: 0.2, weight: 70 },
  { min_quota: 0.2, max_quota: 0.6, weight: 25 },
  { min_quota: 0.6, max_quota: 1, weight: 5 },
]

const DEFAULT_ADVANCED_BANDS: RewardBand[] = [
  { min_quota: 0.5, max_quota: 1.5, weight: 65 },
  { min_quota: 1.5, max_quota: 3, weight: 30 },
  { min_quota: 3, max_quota: 5, weight: 5 },
]

const DEFAULT_CHECKIN_TIERS: CheckinTierConfig[] = [
  {
    tier: 'basic',
    tier_name: '基础签到',
    enabled: true,
    min_balance_quota: 10,
    max_balance_quota: 49,
    min_consume_quota: 5,
    max_consume_quota: 29,
    reward_mode: 'consume_rate',
    reward_min_quota: 0.01,
    reward_max_quota: 2,
    reward_bands: DEFAULT_ENTRY_BANDS,
    reward_min_ratio: 0.01,
    reward_max_ratio: 0.2,
    reward_cap_quota: 2,
  },
  {
    tier: 'medium',
    tier_name: '中级签到',
    enabled: true,
    min_balance_quota: 50,
    max_balance_quota: 85,
    min_consume_quota: 30,
    max_consume_quota: 49,
    reward_mode: 'consume_rate',
    reward_min_quota: 0.05,
    reward_max_quota: 8,
    reward_bands: DEFAULT_BASIC_BANDS,
    reward_min_ratio: 0.03,
    reward_max_ratio: 0.25,
    reward_cap_quota: 8,
  },
  {
    tier: 'plus',
    tier_name: '进阶签到',
    enabled: true,
    min_balance_quota: 86,
    max_balance_quota: 99,
    min_consume_quota: 50,
    max_consume_quota: 99,
    reward_mode: 'consume_rate',
    reward_min_quota: 0.1,
    reward_max_quota: 12,
    reward_bands: [
      { min_quota: 0.1, max_quota: 2, weight: 65 },
      { min_quota: 2, max_quota: 6, weight: 30 },
      { min_quota: 6, max_quota: 12, weight: 5 },
    ],
    reward_min_ratio: 0.04,
    reward_max_ratio: 0.28,
    reward_cap_quota: 12,
  },
  {
    tier: 'advanced',
    tier_name: '高级签到',
    enabled: true,
    min_balance_quota: 100,
    max_balance_quota: 150,
    min_consume_quota: 100,
    max_consume_quota: 0,
    reward_mode: 'consume_rate',
    reward_min_quota: 0.5,
    reward_max_quota: 20,
    reward_bands: DEFAULT_ADVANCED_BANDS,
    reward_min_ratio: 0.05,
    reward_max_ratio: 0.3,
    reward_cap_quota: 20,
  },
]

function normalizeRewardRule(value: string): CheckinRewardRule {
  if (value === 'lowest_eligible') {
    return 'lowest_eligible'
  }
  return 'highest_eligible'
}

function toAmount(value: unknown, fallback = 0): number {
  const numeric = Number(value)
  if (!Number.isFinite(numeric)) return fallback
  if (numeric < 0) return 0
  return Math.round(numeric * 10000) / 10000
}

function toInt(value: unknown, fallback = 0): number {
  const numeric = Number(value)
  if (!Number.isFinite(numeric)) return fallback
  if (numeric < 0) return 0
  return Math.floor(numeric)
}

const WINDOWS_1252_BYTE_BY_CODEPOINT: Record<number, number> = {
  0x20ac: 0x80,
  0x201a: 0x82,
  0x0192: 0x83,
  0x201e: 0x84,
  0x2026: 0x85,
  0x2020: 0x86,
  0x2021: 0x87,
  0x02c6: 0x88,
  0x2030: 0x89,
  0x0160: 0x8a,
  0x2039: 0x8b,
  0x0152: 0x8c,
  0x017d: 0x8e,
  0x2018: 0x91,
  0x2019: 0x92,
  0x201c: 0x93,
  0x201d: 0x94,
  0x2022: 0x95,
  0x2013: 0x96,
  0x2014: 0x97,
  0x02dc: 0x98,
  0x2122: 0x99,
  0x0161: 0x9a,
  0x203a: 0x9b,
  0x0153: 0x9c,
  0x017e: 0x9e,
  0x0178: 0x9f,
}

function repairMojibakeText(value: string): string {
  if (!/[ÃÂÅåçéèœŸ¡€­¾ˆ]/.test(value)) {
    return value
  }

  const bytes: number[] = []
  for (const char of value) {
    const codePoint = char.codePointAt(0) ?? 0
    const byte = WINDOWS_1252_BYTE_BY_CODEPOINT[codePoint] ?? codePoint
    if (byte < 0 || byte > 255) {
      return value
    }
    bytes.push(byte)
  }

  try {
    const repaired = new TextDecoder('utf-8', { fatal: true }).decode(
      new Uint8Array(bytes)
    )
    return /[\u4e00-\u9fff]/.test(repaired) ? repaired : value
  } catch {
    return value
  }
}

function normalizeBandRows(
  rows: unknown,
  fallbackRows: RewardBand[]
): RewardBand[] {
  if (!Array.isArray(rows)) {
    return structuredClone(fallbackRows)
  }
  const normalized = rows
    .map((row) => {
      const record = (row ?? {}) as Record<string, unknown>
      const minQuota = toAmount(record.min_quota, 0)
      const maxQuotaRaw = toAmount(record.max_quota, minQuota)
      const weightRaw = toInt(record.weight, 1)
      const maxQuota = maxQuotaRaw < minQuota ? minQuota : maxQuotaRaw
      const weight = weightRaw <= 0 ? 1 : weightRaw
      return {
        min_quota: minQuota,
        max_quota: maxQuota,
        weight,
      }
    })
    .slice(0, 20)

  if (!normalized.length) {
    return structuredClone(fallbackRows)
  }
  return normalized
}

function parseBandRows(raw: string, fallbackRows: RewardBand[]): RewardBand[] {
  if (typeof raw !== 'string' || raw.trim() === '') {
    return structuredClone(fallbackRows)
  }
  try {
    const parsed = JSON.parse(raw) as unknown
    return normalizeBandRows(parsed, fallbackRows)
  } catch {
    return structuredClone(fallbackRows)
  }
}

function stringifyBandRows(rows: RewardBand[]): string {
  return JSON.stringify(rows)
}

function normalizeRewardMode(value: unknown): 'fixed_quota' | 'consume_rate' {
  return value === 'consume_rate' ? 'consume_rate' : 'fixed_quota'
}

function normalizeCheckinTierRows(raw: unknown): CheckinTierConfig[] {
  if (!Array.isArray(raw)) {
    return structuredClone(DEFAULT_CHECKIN_TIERS)
  }
  const rows = raw
    .map((row, index) => {
      const record = (row ?? {}) as Record<string, unknown>
      const fallback =
        DEFAULT_CHECKIN_TIERS[Math.min(index, DEFAULT_CHECKIN_TIERS.length - 1)]
      const minBalance = toAmount(
        record.min_balance_quota,
        fallback.min_balance_quota
      )
      const maxBalance = toAmount(
        record.max_balance_quota,
        fallback.max_balance_quota
      )
      const minConsume = toAmount(
        record.min_consume_quota,
        fallback.min_consume_quota
      )
      const maxConsume = toAmount(
        record.max_consume_quota,
        fallback.max_consume_quota
      )
      const rewardMinQuota = toAmount(
        record.reward_min_quota,
        fallback.reward_min_quota
      )
      const rewardMaxQuota = toAmount(
        record.reward_max_quota,
        fallback.reward_max_quota
      )
      const rewardMinRatio = roundConfigDecimal(
        Math.max(
          0,
          Math.min(
            1,
            Number(record.reward_min_ratio ?? fallback.reward_min_ratio)
          )
        )
      )
      const rewardMaxRatioRaw = roundConfigDecimal(
        Math.max(
          0,
          Math.min(
            1,
            Number(record.reward_max_ratio ?? fallback.reward_max_ratio)
          )
        )
      )
      return {
        tier: String(record.tier || fallback.tier),
        tier_name: repairMojibakeText(
          String(record.tier_name || fallback.tier_name)
        ),
        enabled: record.enabled !== false,
        min_balance_quota: minBalance,
        max_balance_quota:
          maxBalance > 0 && maxBalance < minBalance ? minBalance : maxBalance,
        min_consume_quota: minConsume,
        max_consume_quota:
          maxConsume > 0 && maxConsume < minConsume ? minConsume : maxConsume,
        reward_mode: normalizeRewardMode(record.reward_mode),
        reward_min_quota: rewardMinQuota,
        reward_max_quota:
          rewardMaxQuota < rewardMinQuota ? rewardMinQuota : rewardMaxQuota,
        reward_bands: normalizeBandRows(
          record.reward_bands,
          fallback.reward_bands
        ),
        reward_min_ratio: rewardMinRatio,
        reward_max_ratio:
          rewardMaxRatioRaw < rewardMinRatio
            ? rewardMinRatio
            : rewardMaxRatioRaw,
        reward_cap_quota: toAmount(
          record.reward_cap_quota,
          fallback.reward_cap_quota
        ),
      }
    })
    .slice(0, 20)

  if (!rows.length) {
    return structuredClone(DEFAULT_CHECKIN_TIERS)
  }
  return rows
}

function parseCheckinTiers(
  raw: unknown
): ParsedConfigResult<CheckinTierConfig[]> {
  let value = raw
  if (typeof raw === 'string') {
    if (raw.trim() === '') {
      return { value: null, error: 'Check-in tiers cannot be empty' }
    }
    try {
      value = JSON.parse(raw) as unknown
    } catch {
      return { value: null, error: 'Check-in tiers must be valid JSON' }
    }
  }
  if (!Array.isArray(value)) {
    return { value: null, error: 'Check-in tiers must be a JSON array' }
  }
  const tiers = normalizeCheckinTierRows(value)
  const enabledTiers = tiers.filter((tier) => tier.enabled)
  if (!enabledTiers.length) {
    return { value: null, error: 'At least one check-in tier must be enabled' }
  }
  const seen = new Set<string>()
  let lastMinConsume = 0
  for (const tier of tiers) {
    if (!tier.tier.trim()) {
      return { value: null, error: 'Tier key cannot be empty' }
    }
    if (seen.has(tier.tier)) {
      return { value: null, error: `Tier key ${tier.tier} is duplicated` }
    }
    seen.add(tier.tier)
    if (!tier.enabled) continue
    if (tier.min_consume_quota < lastMinConsume) {
      return {
        value: null,
        error: 'Enabled tiers must be sorted by minimum daily consumption',
      }
    }
    lastMinConsume = tier.min_consume_quota
  }
  return { value: tiers }
}

function formatCheckinTiersForEditor(raw: unknown): string {
  const parsed = parseCheckinTiers(raw)
  return toEditorJson(parsed.value ?? DEFAULT_CHECKIN_TIERS)
}

function compactCheckinTiers(raw: unknown): string | null {
  const parsed = parseCheckinTiers(raw)
  if (!parsed.value) return null
  return JSON.stringify(parsed.value)
}

function roundConfigDecimal(value: number, digits = 6): number {
  const factor = 10 ** digits
  return Math.round(value * factor) / factor
}

function toEditorJson(value: unknown): string {
  return JSON.stringify(value, null, 2)
}

function parseSoftPityProbabilities(
  raw: unknown
): ParsedConfigResult<number[]> {
  let value = raw
  if (typeof raw === 'string') {
    if (raw.trim() === '') {
      return { value: null, error: 'Soft pity probabilities cannot be empty' }
    }
    try {
      value = JSON.parse(raw) as unknown
    } catch {
      return {
        value: null,
        error: 'Soft pity probabilities must be valid JSON',
      }
    }
  }

  if (!Array.isArray(value)) {
    return {
      value: null,
      error: 'Soft pity probabilities must be a JSON array',
    }
  }
  if (value.length === 0) {
    return {
      value: null,
      error: 'Soft pity probabilities must contain at least one item',
    }
  }
  if (value.length > 100) {
    return {
      value: null,
      error: 'Soft pity probabilities cannot exceed 100 items',
    }
  }

  const normalized: number[] = []
  for (let index = 0; index < value.length; index += 1) {
    const probability = Number(value[index])
    if (!Number.isFinite(probability) || probability < 0 || probability > 1) {
      return {
        value: null,
        error: `Soft pity probability at index ${index} must be between 0 and 1`,
      }
    }
    normalized.push(roundConfigDecimal(probability))
  }

  if (normalized[normalized.length - 1] < 1) {
    return {
      value: null,
      error: 'The final soft pity probability must be 1',
    }
  }

  return { value: normalized }
}

function normalizeSoftPityProbabilities(
  raw: unknown,
  fallback = DEFAULT_SOFT_PITY_PROBABILITIES
): number[] {
  const parsed = parseSoftPityProbabilities(raw)
  if (parsed.value) {
    return parsed.value
  }
  return [...fallback]
}

function formatSoftPityProbabilitiesForEditor(raw: unknown): string {
  return toEditorJson(normalizeSoftPityProbabilities(raw))
}

function compactSoftPityProbabilities(raw: unknown): string | null {
  const parsed = parseSoftPityProbabilities(raw)
  if (!parsed.value) {
    return null
  }
  return JSON.stringify(parsed.value)
}

function parseMilestoneRewards(
  raw: unknown
): ParsedConfigResult<CheckinMilestoneReward[]> {
  let value = raw
  if (typeof raw === 'string') {
    if (raw.trim() === '') {
      return { value: null, error: 'Milestone rewards cannot be empty' }
    }
    try {
      value = JSON.parse(raw) as unknown
    } catch {
      return {
        value: null,
        error: 'Milestone rewards must be valid JSON',
      }
    }
  }

  if (!Array.isArray(value)) {
    return {
      value: null,
      error: 'Milestone rewards must be a JSON array',
    }
  }
  if (value.length === 0) {
    return {
      value: null,
      error: 'Milestone rewards must contain at least one item',
    }
  }
  if (value.length > 20) {
    return {
      value: null,
      error: 'Milestone rewards cannot exceed 20 items',
    }
  }

  let lastDays = 0
  const seenDays = new Set<number>()
  const normalized: CheckinMilestoneReward[] = []
  for (let index = 0; index < value.length; index += 1) {
    const reward = (value[index] ?? {}) as Record<string, unknown>
    const days = toInt(reward.days, 0)
    const rewardRatio = Number(reward.reward_ratio)
    const rewardCapQuota = toAmount(reward.reward_cap_quota, 0)

    if (days <= 0) {
      return {
        value: null,
        error: `Milestone reward at index ${index} must have a positive days value`,
      }
    }
    if (seenDays.has(days)) {
      return {
        value: null,
        error: `Milestone day ${days} is duplicated`,
      }
    }
    if (days < lastDays) {
      return {
        value: null,
        error: 'Milestone rewards must be sorted by ascending days',
      }
    }
    if (!Number.isFinite(rewardRatio) || rewardRatio < 0 || rewardRatio > 1) {
      return {
        value: null,
        error: `Milestone reward ratio at index ${index} must be between 0 and 1`,
      }
    }
    if (rewardCapQuota < 0) {
      return {
        value: null,
        error: `Milestone reward cap at index ${index} cannot be negative`,
      }
    }

    seenDays.add(days)
    lastDays = days
    normalized.push({
      days,
      reward_ratio: roundConfigDecimal(rewardRatio),
      reward_cap_quota: rewardCapQuota,
    })
  }

  return { value: normalized }
}

function normalizeMilestoneRewards(
  raw: unknown,
  fallback = DEFAULT_MILESTONE_REWARDS
): CheckinMilestoneReward[] {
  const parsed = parseMilestoneRewards(raw)
  if (parsed.value) {
    return parsed.value
  }
  return fallback.map((reward) => ({ ...reward }))
}

function formatMilestoneRewardsForEditor(raw: unknown): string {
  return toEditorJson(normalizeMilestoneRewards(raw))
}

function compactMilestoneRewards(raw: unknown): string | null {
  const parsed = parseMilestoneRewards(raw)
  if (!parsed.value) {
    return null
  }
  return JSON.stringify(parsed.value)
}

function parseMakeupGrantRules(
  raw: unknown
): ParsedConfigResult<CheckinMakeupGrantRule[]> {
  let value = raw
  if (typeof raw === 'string') {
    if (raw.trim() === '') {
      return { value: null, error: 'Makeup grant rules cannot be empty' }
    }
    try {
      value = JSON.parse(raw) as unknown
    } catch {
      return {
        value: null,
        error: 'Makeup grant rules must be valid JSON',
      }
    }
  }

  if (!Array.isArray(value)) {
    return {
      value: null,
      error: 'Makeup grant rules must be a JSON array',
    }
  }
  if (value.length > 20) {
    return {
      value: null,
      error: 'Makeup grant rules cannot exceed 20 items',
    }
  }

  let lastDays = 0
  const seenDays = new Set<number>()
  const normalized: CheckinMakeupGrantRule[] = []
  for (let index = 0; index < value.length; index += 1) {
    const rule = (value[index] ?? {}) as Record<string, unknown>
    const days = toInt(rule.days, 0)
    const count = toInt(rule.count, 0)

    if (days <= 0) {
      return {
        value: null,
        error: `Makeup grant rule at index ${index} must have a positive days value`,
      }
    }
    if (days > 3650) {
      return {
        value: null,
        error: `Makeup grant rule days at index ${index} cannot exceed 3650`,
      }
    }
    if (seenDays.has(days)) {
      return {
        value: null,
        error: `Makeup grant rule day ${days} is duplicated`,
      }
    }
    if (days < lastDays) {
      return {
        value: null,
        error: 'Makeup grant rules must be sorted by ascending days',
      }
    }
    if (count <= 0 || count > 100) {
      return {
        value: null,
        error: `Makeup grant rule count at index ${index} must be between 1 and 100`,
      }
    }

    seenDays.add(days)
    lastDays = days
    normalized.push({ days, count })
  }

  return { value: normalized }
}

function normalizeMakeupGrantRules(
  raw: unknown,
  fallback = DEFAULT_MAKEUP_GRANT_RULES
): CheckinMakeupGrantRule[] {
  const parsed = parseMakeupGrantRules(raw)
  if (parsed.value) {
    return parsed.value
  }
  return fallback.map((rule) => ({ ...rule }))
}

function formatMakeupGrantRulesForEditor(raw: unknown): string {
  return toEditorJson(normalizeMakeupGrantRules(raw))
}

function formatAmount(value: unknown): string {
  const amount = Number(value)
  if (!Number.isFinite(amount)) {
    return '0'
  }
  return amount.toLocaleString('zh-CN', {
    minimumFractionDigits: 0,
    maximumFractionDigits: 4,
  })
}

function getProbabilityTag(percent: number): string {
  if (percent >= 50) return 'High'
  if (percent >= 20) return 'Common'
  if (percent >= 8) return 'Medium'
  if (percent >= 3) return 'Rare'
  return 'Very Rare'
}

function getProbabilityCountHint(
  percent: number,
  t: (key: string, options?: Record<string, unknown>) => string
): string {
  const count100 = Math.round(percent)
  if (count100 <= 0) return t('Less than 1 per 100 check-ins')
  return t('About {{count}} per 100 check-ins', { count: count100 })
}

function getRewardModeLabel(
  mode: CheckinTierConfig['reward_mode'],
  t: (key: string, options?: Record<string, unknown>) => string
): string {
  return mode === 'consume_rate'
    ? t('Percentage rebate')
    : t('Fixed amount draw')
}

function asStringNumber(value: number): string {
  if (!Number.isFinite(value)) {
    return '0'
  }
  return String(value)
}

function RewardBandEditor({
  title,
  tierKey,
  bands,
  disabled,
  colorClassName,
  dotClassName,
  onChange,
  t,
}: {
  title: string
  tierKey: string
  bands: RewardBand[]
  disabled: boolean
  colorClassName: string
  dotClassName?: string
  onChange: (rows: RewardBand[]) => void
  t: (key: string, options?: Record<string, unknown>) => string
}) {
  const totalWeight = bands.reduce(
    (sum, row) => sum + (Number(row.weight) || 0),
    0
  )

  const updateRow = (
    index: number,
    field: 'min_quota' | 'max_quota' | 'weight',
    value: string
  ) => {
    const nextRows = bands.map((row) => ({ ...row }))
    if (!nextRows[index]) return
    if (field === 'weight') {
      nextRows[index][field] = toInt(value, nextRows[index][field])
    } else {
      nextRows[index][field] = toAmount(value, nextRows[index][field])
    }
    if (nextRows[index].max_quota < nextRows[index].min_quota) {
      nextRows[index].max_quota = nextRows[index].min_quota
    }
    onChange(nextRows)
  }

  const addRow = () => {
    if (bands.length >= 20) {
      toast.warning(t('A maximum of 20 reward bands is allowed'))
      return
    }
    const lastRow = bands[bands.length - 1] ?? {
      min_quota: 0,
      max_quota: 0,
      weight: 1,
    }
    onChange([
      ...bands,
      {
        min_quota: lastRow.min_quota,
        max_quota: lastRow.max_quota,
        weight: 1,
      },
    ])
  }

  const removeRow = (index: number) => {
    if (bands.length <= 1) {
      toast.warning(t('At least one reward band is required'))
      return
    }
    onChange(bands.filter((_, i) => i !== index))
  }

  return (
    <div className='space-y-3 rounded-lg border p-4'>
      <div className='flex items-center justify-between gap-3'>
        <h4 className='text-sm font-semibold'>{title}</h4>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={addRow}
          disabled={disabled}
        >
          <PlusIcon className='mr-2 h-4 w-4' />
          {t('Add reward band')}
        </Button>
      </div>

      <div className='bg-muted/30 space-y-3 rounded-lg border p-3'>
        <div className='text-sm font-medium'>
          {t('Visual probability preview (estimated over 100 check-ins)')}
        </div>

        <div className='space-y-2'>
          {bands.map((row, index) => {
            const weight = Number(row.weight) || 0
            const percent = totalWeight > 0 ? (weight * 100) / totalWeight : 0
            const itemColorClassName =
              dotClassName ??
              (tierKey === 'entry'
                ? 'text-sky-500'
                : tierKey === 'basic'
                  ? 'text-emerald-500'
                  : 'text-violet-500')
            return (
              <div key={`${tierKey}-preview-${index}`} className='space-y-1.5'>
                <div className='flex items-center justify-between text-xs'>
                  <div className='flex items-center gap-2'>
                    <span className={itemColorClassName}>●</span>
                    <span>
                      {t('Reward range {{index}}', { index: index + 1 })}:{' '}
                      {formatAmount(row.min_quota)} ~{' '}
                      {formatAmount(row.max_quota)}
                    </span>
                  </div>
                  <span className='text-muted-foreground'>
                    {percent.toFixed(2)}%
                  </span>
                </div>
                <Progress value={Math.max(0, Math.min(100, percent))} />
                <div className='text-muted-foreground flex items-center justify-between text-xs'>
                  <span>{t(getProbabilityTag(percent))}</span>
                  <span>{getProbabilityCountHint(percent, t)}</span>
                </div>
              </div>
            )
          })}
        </div>
      </div>

      <div className='space-y-3'>
        {bands.map((row, index) => {
          const weight = Number(row.weight) || 0
          const percent = totalWeight > 0 ? (weight * 100) / totalWeight : 0
          return (
            <div
              key={`${tierKey}-row-${index}`}
              className='space-y-3 rounded-lg border p-3'
            >
              <div className='grid gap-3 md:grid-cols-[1fr_1fr_1fr_auto]'>
                <FormItem>
                  <FormLabel>{t('Minimum reward')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step='0.01'
                      value={asStringNumber(row.min_quota)}
                      disabled={disabled}
                      onChange={(event) =>
                        updateRow(index, 'min_quota', event.target.value)
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Maximum reward')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step='0.01'
                      value={asStringNumber(row.max_quota)}
                      disabled={disabled}
                      onChange={(event) =>
                        updateRow(index, 'max_quota', event.target.value)
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Weight')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={1}
                      step='1'
                      value={asStringNumber(row.weight)}
                      disabled={disabled}
                      onChange={(event) =>
                        updateRow(index, 'weight', event.target.value)
                      }
                    />
                  </FormControl>
                </FormItem>

                <div className='flex items-end'>
                  <Button
                    type='button'
                    variant='ghost'
                    size='icon-sm'
                    onClick={() => removeRow(index)}
                    disabled={disabled}
                    aria-label={t('Delete')}
                  >
                    <Trash2Icon className='text-destructive h-4 w-4' />
                  </Button>
                </div>
              </div>

              <div className='space-y-1'>
                <div className='text-muted-foreground flex items-center justify-between text-xs'>
                  <span>
                    {t('Reward range')}: {formatAmount(row.min_quota)} ~{' '}
                    {formatAmount(row.max_quota)}
                  </span>
                  <span>
                    {t('Probability')}: {percent.toFixed(2)}%
                  </span>
                </div>
                <Progress
                  className={colorClassName}
                  value={Math.max(2, Math.min(100, percent))}
                />
              </div>
            </div>
          )
        })}
      </div>

      <div className='text-muted-foreground text-xs'>
        {t('Total weight')}: {totalWeight}
      </div>
    </div>
  )
}

const TIER_ACCENTS = [
  {
    border: 'border-sky-500/30',
    dot: 'text-sky-500',
    progress: '[&_[data-slot=progress-indicator]]:bg-sky-500',
  },
  {
    border: 'border-emerald-500/30',
    dot: 'text-emerald-500',
    progress: '[&_[data-slot=progress-indicator]]:bg-emerald-500',
  },
  {
    border: 'border-amber-500/30',
    dot: 'text-amber-500',
    progress: '[&_[data-slot=progress-indicator]]:bg-amber-500',
  },
  {
    border: 'border-violet-500/30',
    dot: 'text-violet-500',
    progress: '[&_[data-slot=progress-indicator]]:bg-violet-500',
  },
] as const

function tierAccent(index: number) {
  return TIER_ACCENTS[index % TIER_ACCENTS.length]
}

function updateTierAt(
  tiers: CheckinTierConfig[],
  index: number,
  patch: Partial<CheckinTierConfig>
): CheckinTierConfig[] {
  return tiers.map((tier, tierIndex) =>
    tierIndex === index ? { ...tier, ...patch } : tier
  )
}

function CheckinTierVisualEditor({
  tiers,
  disabled,
  onChange,
  t,
}: {
  tiers: CheckinTierConfig[]
  disabled: boolean
  onChange: (tiers: CheckinTierConfig[]) => void
  t: (key: string, options?: Record<string, unknown>) => string
}) {
  return (
    <div className='space-y-4'>
      <div className='space-y-1'>
        <h3 className='text-base font-semibold'>
          {t('Daily consumption check-in tiers')}
        </h3>
        <p className='text-muted-foreground text-sm'>
          {t(
            'These are spending qualification tiers. A user first matches a tier by today spending, then the matched tier decides the reward formula.'
          )}
        </p>
      </div>

      <div className='grid gap-4'>
        {tiers.map((tier, index) => {
          const accent = tierAccent(index)
          const tierEnabled = !disabled && tier.enabled
          return (
            <div
              key={`${tier.tier}-${index}`}
              className={`space-y-4 rounded-lg border p-4 ${accent.border}`}
            >
              <div className='flex flex-col gap-3 md:flex-row md:items-start md:justify-between'>
                <div className='space-y-1'>
                  <div className='flex items-center gap-2'>
                    <span className={accent.dot}>●</span>
                    <h4 className='font-semibold'>
                      {t('Daily spending tier {{index}}: {{name}}', {
                        index: index + 1,
                        name: tier.tier_name || tier.tier,
                      })}
                    </h4>
                  </div>
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'A user whose spending today is {{min}} to {{max}} matches this tier.',
                      {
                        min: formatAmount(tier.min_consume_quota),
                        max:
                          tier.max_consume_quota > 0
                            ? formatAmount(tier.max_consume_quota)
                            : t('unlimited'),
                      }
                    )}
                  </p>
                  <p className='text-muted-foreground text-sm'>
                    {tier.reward_mode === 'consume_rate'
                      ? t(
                          'Current formula: reward = today spending × a random ratio from {{minRatio}} to {{maxRatio}}, then capped at {{cap}}.',
                          {
                            minRatio: `${formatAmount(tier.reward_min_ratio * 100)}%`,
                            maxRatio: `${formatAmount(tier.reward_max_ratio * 100)}%`,
                            cap:
                              tier.reward_cap_quota > 0
                                ? formatAmount(tier.reward_cap_quota)
                                : t('unlimited'),
                          }
                        )
                      : t(
                          'Current formula: randomly draw one fixed reward amount from the fixed reward ranges below.'
                        )}
                  </p>
                </div>

                <div className='flex items-center gap-2'>
                  <span className='text-muted-foreground text-sm'>
                    {t('Enabled')}
                  </span>
                  <Switch
                    checked={tier.enabled}
                    onCheckedChange={(value) =>
                      onChange(updateTierAt(tiers, index, { enabled: value }))
                    }
                    disabled={disabled}
                  />
                </div>
              </div>

              <div className='grid gap-4 md:grid-cols-2 lg:grid-cols-4'>
                <FormItem>
                  <FormLabel>{t('Tier display name')}</FormLabel>
                  <FormControl>
                    <Input
                      value={tier.tier_name}
                      disabled={disabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            tier_name: event.target.value,
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Reward mode')}</FormLabel>
                  <Select
                    value={tier.reward_mode}
                    disabled={disabled}
                    onValueChange={(value) =>
                      onChange(
                        updateTierAt(tiers, index, {
                          reward_mode: normalizeRewardMode(value),
                        })
                      )
                    }
                  >
                    <FormControl>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      <SelectItem value='consume_rate'>
                        {t('Percentage rebate')}
                      </SelectItem>
                      <SelectItem value='fixed_quota'>
                        {t('Fixed amount draw')}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Minimum daily consumption')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step='1'
                      value={asStringNumber(tier.min_consume_quota)}
                      disabled={disabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            min_consume_quota: toAmount(event.target.value),
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>
                    {t('Maximum daily consumption (0 means unlimited)')}
                  </FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step='1'
                      value={asStringNumber(tier.max_consume_quota)}
                      disabled={disabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            max_consume_quota: toAmount(event.target.value),
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Reward cap')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step='0.01'
                      value={asStringNumber(tier.reward_cap_quota)}
                      disabled={disabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            reward_cap_quota: toAmount(event.target.value),
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>
              </div>

              <div className='grid gap-4 md:grid-cols-2 lg:grid-cols-4'>
                <FormItem>
                  <FormLabel>{t('Minimum reward ratio')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      max={1}
                      step='0.01'
                      value={asStringNumber(tier.reward_min_ratio)}
                      disabled={!tierEnabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            reward_min_ratio: roundConfigDecimal(
                              Number(event.target.value)
                            ),
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Maximum reward ratio')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      max={1}
                      step='0.01'
                      value={asStringNumber(tier.reward_max_ratio)}
                      disabled={!tierEnabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            reward_max_ratio: roundConfigDecimal(
                              Number(event.target.value)
                            ),
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Minimum reward')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step='0.01'
                      value={asStringNumber(tier.reward_min_quota)}
                      disabled={!tierEnabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            reward_min_quota: toAmount(event.target.value),
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>

                <FormItem>
                  <FormLabel>{t('Maximum reward')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step='0.01'
                      value={asStringNumber(tier.reward_max_quota)}
                      disabled={!tierEnabled}
                      onChange={(event) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            reward_max_quota: toAmount(event.target.value),
                          })
                        )
                      }
                    />
                  </FormControl>
                </FormItem>
              </div>

              {tier.reward_mode === 'consume_rate' && (
                <div className='rounded-lg border border-sky-500/30 bg-sky-500/5 p-4 text-sm'>
                  <div className='font-medium'>
                    {t('Fixed reward ranges are not used in percentage rebate mode.')}
                  </div>
                  <div className='text-muted-foreground mt-1'>
                    {t(
                      'They are kept below as advanced compatibility settings for fixed amount draw mode.'
                    )}
                  </div>
                </div>
              )}

              <Accordion
                multiple={false}
                defaultValue={
                  tier.reward_mode === 'fixed_quota'
                    ? ['fixed-reward-ranges']
                    : undefined
                }
              >
                <AccordionItem
                  value='fixed-reward-ranges'
                  className='rounded-lg border px-4'
                >
                  <AccordionTrigger>
                    <div className='space-y-1 text-left'>
                      <div>
                        {t('Fixed amount reward ranges')}
                        <span className='text-muted-foreground ml-2 text-xs font-normal'>
                          {getRewardModeLabel(tier.reward_mode, t)}
                        </span>
                      </div>
                      <div className='text-muted-foreground text-xs font-normal'>
                        {t(
                          'These ranges only control reward amount probability when reward mode is fixed amount draw.'
                        )}
                      </div>
                    </div>
                  </AccordionTrigger>
                  <AccordionContent className='pb-4'>
                    <RewardBandEditor
                      title={t('{{name}} fixed reward amount distribution', {
                        name: tier.tier_name || tier.tier,
                      })}
                      tierKey={tier.tier}
                      bands={tier.reward_bands}
                      disabled={!tierEnabled}
                      colorClassName={accent.progress}
                      dotClassName={accent.dot}
                      onChange={(rows) =>
                        onChange(
                          updateTierAt(tiers, index, {
                            reward_bands: normalizeBandRows(
                              rows,
                              tier.reward_bands
                            ),
                          })
                        )
                      }
                      t={t}
                    />
                  </AccordionContent>
                </AccordionItem>
              </Accordion>
            </div>
          )
        })}
      </div>
    </div>
  )
}

function MilestoneRewardsVisualEditor({
  rewards,
  disabled,
  onChange,
  t,
}: {
  rewards: CheckinMilestoneReward[]
  disabled: boolean
  onChange: (rewards: CheckinMilestoneReward[]) => void
  t: (key: string, options?: Record<string, unknown>) => string
}) {
  const updateRow = (
    index: number,
    patch: Partial<CheckinMilestoneReward>
  ) => {
    onChange(
      rewards.map((reward, rewardIndex) =>
        rewardIndex === index ? { ...reward, ...patch } : reward
      )
    )
  }

  const addRow = () => {
    const last = rewards[rewards.length - 1]
    onChange([
      ...rewards,
      {
        days: (last?.days ?? 0) + 7,
        reward_ratio: last?.reward_ratio ?? 0.01,
        reward_cap_quota: last?.reward_cap_quota ?? 5,
      },
    ])
  }

  const removeRow = (index: number) => {
    if (rewards.length <= 1) {
      toast.warning(t('At least one milestone reward is required'))
      return
    }
    onChange(rewards.filter((_, rewardIndex) => rewardIndex !== index))
  }

  return (
    <div className='space-y-4 rounded-lg border p-4'>
      <div className='flex flex-col gap-3 md:flex-row md:items-start md:justify-between'>
        <div className='space-y-1'>
          <h3 className='text-base font-semibold'>
            {t('Consecutive check-in rewards')}
          </h3>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Configure milestone rewards for continuous valid check-ins. These are separate from the daily consumption tier reward.'
            )}
          </p>
        </div>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={addRow}
          disabled={disabled || rewards.length >= 20}
        >
          <PlusIcon className='mr-2 h-4 w-4' />
          {t('Add milestone')}
        </Button>
      </div>

      <div className='grid gap-3'>
        {rewards.map((reward, index) => (
          <div
            key={`${reward.days}-${index}`}
            className='grid gap-3 rounded-lg border p-3 md:grid-cols-[1fr_1fr_1fr_auto]'
          >
            <FormItem>
              <FormLabel>{t('Continuous check-in days')}</FormLabel>
              <FormControl>
                <Input
                  type='number'
                  min={1}
                  max={3650}
                  step='1'
                  value={asStringNumber(reward.days)}
                  disabled={disabled}
                  onChange={(event) =>
                    updateRow(index, { days: toInt(event.target.value, 1) })
                  }
                />
              </FormControl>
            </FormItem>

            <FormItem>
              <FormLabel>{t('Milestone reward ratio')}</FormLabel>
              <FormControl>
                <Input
                  type='number'
                  min={0}
                  max={1}
                  step='0.01'
                  value={asStringNumber(reward.reward_ratio)}
                  disabled={disabled}
                  onChange={(event) =>
                    updateRow(index, {
                      reward_ratio: roundConfigDecimal(
                        Number(event.target.value)
                      ),
                    })
                  }
                />
              </FormControl>
            </FormItem>

            <FormItem>
              <FormLabel>{t('Milestone reward cap')}</FormLabel>
              <FormControl>
                <Input
                  type='number'
                  min={0}
                  step='0.01'
                  value={asStringNumber(reward.reward_cap_quota)}
                  disabled={disabled}
                  onChange={(event) =>
                    updateRow(index, {
                      reward_cap_quota: toAmount(event.target.value),
                    })
                  }
                />
              </FormControl>
            </FormItem>

            <div className='flex items-end'>
              <Button
                type='button'
                variant='ghost'
                size='icon-sm'
                onClick={() => removeRow(index)}
                disabled={disabled}
                aria-label={t('Delete')}
              >
                <Trash2Icon className='text-destructive h-4 w-4' />
              </Button>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

function MakeupGrantRulesVisualEditor({
  rules,
  disabled,
  onChange,
  t,
}: {
  rules: CheckinMakeupGrantRule[]
  disabled: boolean
  onChange: (rules: CheckinMakeupGrantRule[]) => void
  t: (key: string, options?: Record<string, unknown>) => string
}) {
  const updateRow = (
    index: number,
    patch: Partial<CheckinMakeupGrantRule>
  ) => {
    onChange(
      rules.map((rule, ruleIndex) =>
        ruleIndex === index ? { ...rule, ...patch } : rule
      )
    )
  }

  const addRow = () => {
    const last = rules[rules.length - 1]
    onChange([
      ...rules,
      {
        days: (last?.days ?? 0) + 10,
        count: last?.count ?? 1,
      },
    ])
  }

  const removeRow = (index: number) => {
    onChange(rules.filter((_, ruleIndex) => ruleIndex !== index))
  }

  return (
    <div className='space-y-4 rounded-lg border p-4'>
      <div className='flex flex-col gap-3 md:flex-row md:items-start md:justify-between'>
        <div className='space-y-1'>
          <h3 className='text-base font-semibold'>
            {t('Makeup card milestone rules')}
          </h3>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Grant makeup cards when users reach configured continuous check-in day milestones.'
            )}
          </p>
        </div>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={addRow}
          disabled={disabled || rules.length >= 20}
        >
          <PlusIcon className='mr-2 h-4 w-4' />
          {t('Add rule')}
        </Button>
      </div>

      {rules.length === 0 ? (
        <div className='text-muted-foreground rounded-lg border border-dashed p-4 text-sm'>
          {t('No makeup card milestone rules configured.')}
        </div>
      ) : (
        <div className='grid gap-3'>
          {rules.map((rule, index) => (
            <div
              key={`${rule.days}-${index}`}
              className='grid gap-3 rounded-lg border p-3 md:grid-cols-[1fr_1fr_auto]'
            >
              <FormItem>
                <FormLabel>{t('Continuous check-in days')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={3650}
                    step='1'
                    value={asStringNumber(rule.days)}
                    disabled={disabled}
                    onChange={(event) =>
                      updateRow(index, { days: toInt(event.target.value, 1) })
                    }
                  />
                </FormControl>
              </FormItem>

              <FormItem>
                <FormLabel>{t('Makeup cards granted')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={100}
                    step='1'
                    value={asStringNumber(rule.count)}
                    disabled={disabled}
                    onChange={(event) =>
                      updateRow(index, { count: toInt(event.target.value, 1) })
                    }
                  />
                </FormControl>
              </FormItem>

              <div className='flex items-end'>
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-sm'
                  onClick={() => removeRow(index)}
                  disabled={disabled}
                  aria-label={t('Delete')}
                >
                  <Trash2Icon className='text-destructive h-4 w-4' />
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

function SoftPityProbabilitiesVisualEditor({
  probabilities,
  disabled,
  onChange,
  t,
}: {
  probabilities: number[]
  disabled: boolean
  onChange: (probabilities: number[]) => void
  t: (key: string, options?: Record<string, unknown>) => string
}) {
  const updateRow = (index: number, value: number) => {
    onChange(
      probabilities.map((probability, probabilityIndex) =>
        probabilityIndex === index ? roundConfigDecimal(value) : probability
      )
    )
  }

  const addRow = () => {
    const next = [...probabilities]
    const insertIndex = Math.max(0, next.length - 1)
    next.splice(insertIndex, 0, next[insertIndex - 1] ?? 0.05)
    next[next.length - 1] = 1
    onChange(next.slice(0, 100))
  }

  const removeRow = (index: number) => {
    if (probabilities.length <= 1) {
      toast.warning(t('At least one soft pity probability is required'))
      return
    }
    const next = probabilities.filter(
      (_, probabilityIndex) => probabilityIndex !== index
    )
    next[next.length - 1] = 1
    onChange(next)
  }

  return (
    <div className='space-y-4 rounded-lg border p-4'>
      <div className='flex flex-col gap-3 md:flex-row md:items-start md:justify-between'>
        <div className='space-y-1'>
          <h3 className='text-base font-semibold'>
            {t('Soft pity probability table')}
          </h3>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Each row is the chance to hit the current tier maximum reward after that many consecutive misses. The final row must stay at 100%.'
            )}
          </p>
        </div>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={addRow}
          disabled={disabled || probabilities.length >= 100}
        >
          <PlusIcon className='mr-2 h-4 w-4' />
          {t('Add probability')}
        </Button>
      </div>

      <div className='grid gap-3 md:grid-cols-2 lg:grid-cols-3'>
        {probabilities.map((probability, index) => {
          const isFinal = index === probabilities.length - 1
          return (
            <div
              key={`${index}-${probability}`}
              className='grid grid-cols-[1fr_auto] gap-3 rounded-lg border p-3'
            >
              <FormItem>
                <FormLabel>
                  {t('Miss count {{count}} probability', { count: index })}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    max={1}
                    step='0.01'
                    value={asStringNumber(probability)}
                    disabled={disabled || isFinal}
                    onChange={(event) =>
                      updateRow(index, Number(event.target.value))
                    }
                  />
                </FormControl>
                <FormDescription>
                  {t('{{percent}}% top reward chance', {
                    percent: formatAmount(probability * 100),
                  })}
                </FormDescription>
              </FormItem>

              <div className='flex items-start pt-7'>
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-sm'
                  onClick={() => removeRow(index)}
                  disabled={disabled || isFinal}
                  aria-label={t('Delete')}
                >
                  <Trash2Icon className='text-destructive h-4 w-4' />
                </Button>
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

function LegacyTierCompatibilityFields({
  form,
  enabled,
  disabled,
  t,
}: {
  form: ReturnType<typeof useForm<Values>>
  enabled: boolean
  disabled: boolean
  t: (key: string, options?: Record<string, unknown>) => string
}) {
  const advancedEnabled = form.watch('advancedEnabled')
  const entryBands = form.watch('entryRewardBands')
  const basicBands = form.watch('basicRewardBands')
  const advancedBands = form.watch('advancedRewardBands')

  const setBands = (
    field: 'entryRewardBands' | 'basicRewardBands' | 'advancedRewardBands',
    rows: RewardBand[]
  ) => {
    const fallbackRows =
      field === 'entryRewardBands'
        ? DEFAULT_ENTRY_BANDS
        : field === 'basicRewardBands'
          ? DEFAULT_BASIC_BANDS
          : DEFAULT_ADVANCED_BANDS
    form.setValue(field, normalizeBandRows(rows, fallbackRows), {
      shouldDirty: true,
      shouldTouch: true,
      shouldValidate: true,
    })
  }

  return (
    <div className='space-y-4'>
      <div className='rounded-lg border border-amber-500/30 bg-amber-500/5 p-4'>
        <div className='text-sm font-medium'>
          {t('Legacy three-tier compatibility fallback')}
        </div>
        <div className='text-muted-foreground mt-1 text-sm'>
          {t(
            'The current runtime uses the dynamic tier list above whenever checkin_setting.tiers is not empty. These legacy three-tier fields only apply if that list is empty.'
          )}
        </div>
      </div>

      <div className='space-y-4 rounded-lg border p-4'>
        <h3 className='text-base font-semibold'>{t('Entry tier fallback')}</h3>
        <div className='grid gap-4 md:grid-cols-2'>
          <FormField
            control={form.control}
            name='entryMinBalanceQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Entry tier minimum balance')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='entryMaxBalanceQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Entry tier maximum balance (0 means unlimited)')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='entryMinConsumeQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Entry tier minimum daily consumption')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='entryMaxConsumeQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t(
                    'Entry tier maximum daily consumption (0 means unlimited)'
                  )}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='entryMinQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Entry tier minimum reward')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='0.01'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='entryMaxQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Entry tier maximum reward')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='0.01'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>
        <RewardBandEditor
          title={t('Entry tier probability distribution')}
          tierKey='entry'
          bands={entryBands}
          disabled={disabled || !enabled}
          colorClassName='[&_[data-slot=progress-indicator]]:bg-sky-500'
          onChange={(rows) => setBands('entryRewardBands', rows)}
          t={t}
        />
      </div>

      <div className='space-y-4 rounded-lg border p-4'>
        <h3 className='text-base font-semibold'>{t('Basic tier fallback')}</h3>
        <div className='grid gap-4 md:grid-cols-2'>
          <FormField
            control={form.control}
            name='basicMinBalanceQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Basic tier minimum balance')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='basicMaxBalanceQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Basic tier maximum balance (0 means unlimited)')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='basicMinConsumeQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Basic tier minimum daily consumption')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='basicMaxConsumeQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t(
                    'Basic tier maximum daily consumption (0 means unlimited)'
                  )}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='minQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Basic tier minimum reward')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='0.01'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='maxQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Basic tier maximum reward')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='0.01'
                    disabled={disabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>
        <RewardBandEditor
          title={t('Basic tier probability distribution')}
          tierKey='basic'
          bands={basicBands}
          disabled={disabled || !enabled}
          colorClassName='[&_[data-slot=progress-indicator]]:bg-emerald-500'
          onChange={(rows) => setBands('basicRewardBands', rows)}
          t={t}
        />
      </div>

      <FormField
        control={form.control}
        name='advancedEnabled'
        render={({ field }) => (
          <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
            <div className='space-y-0.5'>
              <FormLabel className='text-base'>
                {t('Enable advanced check-in')}
              </FormLabel>
              <FormDescription>
                {t('Enable higher-tier check-in rewards')}
              </FormDescription>
            </div>
            <FormControl>
              <Switch
                checked={field.value}
                onCheckedChange={field.onChange}
                disabled={disabled}
              />
            </FormControl>
          </FormItem>
        )}
      />

      <div className='space-y-4 rounded-lg border p-4'>
        <h3 className='text-base font-semibold'>
          {t('Advanced tier fallback')}
        </h3>
        <div className='grid gap-4 md:grid-cols-2'>
          <FormField
            control={form.control}
            name='advancedMinBalanceQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Advanced tier minimum balance')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled || !advancedEnabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='advancedMaxBalanceQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Advanced tier maximum balance (0 means unlimited)')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled || !advancedEnabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='advancedMinConsumeQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Advanced tier minimum daily consumption')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled || !advancedEnabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='advancedMaxConsumeQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t(
                    'Advanced tier maximum daily consumption (0 means unlimited)'
                  )}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='1'
                    disabled={disabled || !advancedEnabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='advancedMinQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Advanced tier minimum reward')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='0.01'
                    disabled={disabled || !advancedEnabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='advancedMaxQuota'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Advanced tier maximum reward')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step='0.01'
                    disabled={disabled || !advancedEnabled}
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>
        <RewardBandEditor
          title={t('Advanced tier probability distribution')}
          tierKey='advanced'
          bands={advancedBands}
          disabled={disabled || !enabled || !advancedEnabled}
          colorClassName='[&_[data-slot=progress-indicator]]:bg-violet-500'
          onChange={(rows) => setBands('advancedRewardBands', rows)}
          t={t}
        />
      </div>
    </div>
  )
}

export function CheckinSettingsSection({
  defaultValues,
}: {
  defaultValues: CheckinDefaultValues
}) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const normalizedDefaults = useMemo<Values>(
    () => ({
      enabled: defaultValues.enabled,
      lotteryEnabled: defaultValues.lotteryEnabled,
      lotteryBasicTierMultiplier: toAmount(
        defaultValues.lotteryBasicTierMultiplier,
        0.6
      ),
      lotteryMediumTierMultiplier: toAmount(
        defaultValues.lotteryMediumTierMultiplier,
        1
      ),
      lotteryAdvancedTierMultiplier: toAmount(
        defaultValues.lotteryAdvancedTierMultiplier,
        1.8
      ),
      entryMinBalanceQuota: toAmount(defaultValues.entryMinBalanceQuota, 0),
      entryMaxBalanceQuota: toAmount(defaultValues.entryMaxBalanceQuota, 0),
      entryMinConsumeQuota: toAmount(defaultValues.entryMinConsumeQuota, 0),
      entryMaxConsumeQuota: toAmount(defaultValues.entryMaxConsumeQuota, 0),
      entryMinQuota: toAmount(defaultValues.entryMinQuota, 0),
      entryMaxQuota: toAmount(defaultValues.entryMaxQuota, 0),
      entryRewardBands: parseBandRows(
        defaultValues.entryRewardBands,
        DEFAULT_ENTRY_BANDS
      ),
      minQuota: toAmount(defaultValues.minQuota, 0),
      maxQuota: toAmount(defaultValues.maxQuota, 0),
      basicMinBalanceQuota: toAmount(defaultValues.basicMinBalanceQuota, 0),
      basicMaxBalanceQuota: toAmount(defaultValues.basicMaxBalanceQuota, 0),
      basicMinConsumeQuota: toAmount(defaultValues.basicMinConsumeQuota, 0),
      basicMaxConsumeQuota: toAmount(defaultValues.basicMaxConsumeQuota, 0),
      basicRewardBands: parseBandRows(
        defaultValues.basicRewardBands,
        DEFAULT_BASIC_BANDS
      ),
      advancedEnabled: defaultValues.advancedEnabled,
      advancedMinBalanceQuota: toAmount(
        defaultValues.advancedMinBalanceQuota,
        0
      ),
      advancedMaxBalanceQuota: toAmount(
        defaultValues.advancedMaxBalanceQuota,
        0
      ),
      advancedMinConsumeQuota: toAmount(
        defaultValues.advancedMinConsumeQuota,
        0
      ),
      advancedMaxConsumeQuota: toAmount(
        defaultValues.advancedMaxConsumeQuota,
        0
      ),
      advancedMinQuota: toAmount(defaultValues.advancedMinQuota, 0),
      advancedMaxQuota: toAmount(defaultValues.advancedMaxQuota, 0),
      advancedRewardBands: parseBandRows(
        defaultValues.advancedRewardBands,
        DEFAULT_ADVANCED_BANDS
      ),
      minIntervalHours: toInt(defaultValues.minIntervalHours, 24),
      weeklyRewardCapQuota: toAmount(defaultValues.weeklyRewardCapQuota, 0),
      dailyRewardBudgetRatio: toAmount(
        defaultValues.dailyRewardBudgetRatio,
        0.2
      ),
      rewardRule: normalizeRewardRule(defaultValues.rewardRule),
      tiers: formatCheckinTiersForEditor(defaultValues.tiers),
      softPityProbabilities: formatSoftPityProbabilitiesForEditor(
        defaultValues.softPityProbabilities
      ),
      milestoneRewards: formatMilestoneRewardsForEditor(
        defaultValues.milestoneRewards
      ),
      makeupEnabled: defaultValues.makeupEnabled,
      makeupGrantIntervalDay: toInt(defaultValues.makeupGrantIntervalDay, 7),
      makeupGrantCount: toInt(defaultValues.makeupGrantCount, 1),
      makeupGrantRules: formatMakeupGrantRulesForEditor(
        defaultValues.makeupGrantRules
      ),
      makeupMaxBackfillDays: toInt(defaultValues.makeupMaxBackfillDays, 30),
    }),
    [defaultValues]
  )

  const form = useForm<Values>({
    resolver: zodResolver(schema) as unknown as Resolver<Values>,
    defaultValues: normalizedDefaults,
  })

  // Serialized-gated reset: only re-sync the form when normalizedDefaults
  // content actually changed (server refetch), not on reference recreation.
  useResetForm(form, normalizedDefaults)

  const { isDirty, isSubmitting } = form.formState
  const enabled = form.watch('enabled')
  const makeupEnabled = form.watch('makeupEnabled')
  const tiersValue = form.watch('tiers')
  const milestoneRewardsValue = form.watch('milestoneRewards')
  const softPityProbabilitiesValue = form.watch('softPityProbabilities')
  const makeupGrantRulesValue = form.watch('makeupGrantRules')
  const visualTiers =
    parseCheckinTiers(tiersValue).value ?? DEFAULT_CHECKIN_TIERS
  const visualMilestoneRewards =
    parseMilestoneRewards(milestoneRewardsValue).value ??
    DEFAULT_MILESTONE_REWARDS
  const visualSoftPityProbabilities =
    parseSoftPityProbabilities(softPityProbabilitiesValue).value ??
    DEFAULT_SOFT_PITY_PROBABILITIES
  const visualMakeupGrantRules =
    parseMakeupGrantRules(makeupGrantRulesValue).value ??
    DEFAULT_MAKEUP_GRANT_RULES

  const setVisualTiers = (tiers: CheckinTierConfig[]) => {
    form.setValue('tiers', toEditorJson(normalizeCheckinTierRows(tiers)), {
      shouldDirty: true,
      shouldTouch: true,
      shouldValidate: true,
    })
  }

  const setVisualMilestoneRewards = (rewards: CheckinMilestoneReward[]) => {
    form.setValue(
      'milestoneRewards',
      toEditorJson(
        rewards.map((reward) => ({
          days: toInt(reward.days, 1),
          reward_ratio: roundConfigDecimal(Number(reward.reward_ratio)),
          reward_cap_quota: toAmount(reward.reward_cap_quota),
        }))
      ),
      {
        shouldDirty: true,
        shouldTouch: true,
        shouldValidate: true,
      }
    )
  }

  const setVisualSoftPityProbabilities = (probabilities: number[]) => {
    const normalized = probabilities.map((probability, index) =>
      index === probabilities.length - 1
        ? 1
        : roundConfigDecimal(Math.max(0, Math.min(1, Number(probability))))
    )
    form.setValue('softPityProbabilities', toEditorJson(normalized), {
      shouldDirty: true,
      shouldTouch: true,
      shouldValidate: true,
    })
  }

  const setVisualMakeupGrantRules = (rules: CheckinMakeupGrantRule[]) => {
    form.setValue(
      'makeupGrantRules',
      toEditorJson(
        rules.map((rule) => ({
          days: toInt(rule.days, 1),
          count: Math.min(100, Math.max(1, toInt(rule.count, 1))),
        }))
      ),
      {
        shouldDirty: true,
        shouldTouch: true,
        shouldValidate: true,
      }
    )
  }

  async function onSubmit(values: Values) {
    const softPityResult = parseSoftPityProbabilities(
      values.softPityProbabilities
    )
    const milestoneResult = parseMilestoneRewards(values.milestoneRewards)
    const tiersResult = parseCheckinTiers(values.tiers)
    const makeupGrantRulesResult = parseMakeupGrantRules(
      values.makeupGrantRules
    )
    if (
      !softPityResult.value ||
      !milestoneResult.value ||
      !tiersResult.value ||
      !makeupGrantRulesResult.value
    ) {
      toast.error(t('Please fix invalid check-in JSON configuration first'))
      return
    }

    const normalizedValues: Values = {
      ...values,
      entryRewardBands: normalizeBandRows(
        values.entryRewardBands,
        DEFAULT_ENTRY_BANDS
      ),
      basicRewardBands: normalizeBandRows(
        values.basicRewardBands,
        DEFAULT_BASIC_BANDS
      ),
      advancedRewardBands: normalizeBandRows(
        values.advancedRewardBands,
        DEFAULT_ADVANCED_BANDS
      ),
      rewardRule: normalizeRewardRule(values.rewardRule),
      lotteryBasicTierMultiplier: toAmount(
        values.lotteryBasicTierMultiplier,
        0.6
      ),
      lotteryMediumTierMultiplier: toAmount(
        values.lotteryMediumTierMultiplier,
        1
      ),
      lotteryAdvancedTierMultiplier: toAmount(
        values.lotteryAdvancedTierMultiplier,
        1.8
      ),
      softPityProbabilities: toEditorJson(softPityResult.value),
      milestoneRewards: toEditorJson(milestoneResult.value),
      tiers: toEditorJson(tiersResult.value),
      makeupGrantIntervalDay: toInt(values.makeupGrantIntervalDay, 7),
      makeupGrantCount: toInt(values.makeupGrantCount, 1),
      makeupGrantRules: toEditorJson(makeupGrantRulesResult.value),
      makeupMaxBackfillDays: toInt(values.makeupMaxBackfillDays, 30),
    }

    const softPityStorageValue = JSON.stringify(softPityResult.value)
    const milestoneRewardsStorageValue = JSON.stringify(milestoneResult.value)
    const tiersStorageValue = JSON.stringify(tiersResult.value)
    const makeupGrantRulesStorageValue = JSON.stringify(
      makeupGrantRulesResult.value
    )

    const updates = [
      { key: 'checkin_setting.enabled', value: normalizedValues.enabled },
      {
        key: 'lottery_setting.enabled',
        value: normalizedValues.lotteryEnabled,
      },
      {
        key: 'lottery_setting.basic_tier_multiplier',
        value: normalizedValues.lotteryBasicTierMultiplier,
      },
      {
        key: 'lottery_setting.medium_tier_multiplier',
        value: normalizedValues.lotteryMediumTierMultiplier,
      },
      {
        key: 'lottery_setting.advanced_tier_multiplier',
        value: normalizedValues.lotteryAdvancedTierMultiplier,
      },
      {
        key: 'checkin_setting.entry_min_balance_quota',
        value: normalizedValues.entryMinBalanceQuota,
      },
      {
        key: 'checkin_setting.entry_max_balance_quota',
        value: normalizedValues.entryMaxBalanceQuota,
      },
      {
        key: 'checkin_setting.entry_min_consume_quota',
        value: normalizedValues.entryMinConsumeQuota,
      },
      {
        key: 'checkin_setting.entry_max_consume_quota',
        value: normalizedValues.entryMaxConsumeQuota,
      },
      {
        key: 'checkin_setting.entry_min_quota',
        value: normalizedValues.entryMinQuota,
      },
      {
        key: 'checkin_setting.entry_max_quota',
        value: normalizedValues.entryMaxQuota,
      },
      {
        key: 'checkin_setting.entry_reward_bands',
        value: stringifyBandRows(normalizedValues.entryRewardBands),
      },
      { key: 'checkin_setting.min_quota', value: normalizedValues.minQuota },
      { key: 'checkin_setting.max_quota', value: normalizedValues.maxQuota },
      {
        key: 'checkin_setting.basic_min_balance_quota',
        value: normalizedValues.basicMinBalanceQuota,
      },
      {
        key: 'checkin_setting.basic_max_balance_quota',
        value: normalizedValues.basicMaxBalanceQuota,
      },
      {
        key: 'checkin_setting.basic_min_consume_quota',
        value: normalizedValues.basicMinConsumeQuota,
      },
      {
        key: 'checkin_setting.basic_max_consume_quota',
        value: normalizedValues.basicMaxConsumeQuota,
      },
      {
        key: 'checkin_setting.basic_reward_bands',
        value: stringifyBandRows(normalizedValues.basicRewardBands),
      },
      {
        key: 'checkin_setting.advanced_enabled',
        value: normalizedValues.advancedEnabled,
      },
      {
        key: 'checkin_setting.advanced_min_balance_quota',
        value: normalizedValues.advancedMinBalanceQuota,
      },
      {
        key: 'checkin_setting.advanced_max_balance_quota',
        value: normalizedValues.advancedMaxBalanceQuota,
      },
      {
        key: 'checkin_setting.advanced_min_consume_quota',
        value: normalizedValues.advancedMinConsumeQuota,
      },
      {
        key: 'checkin_setting.advanced_max_consume_quota',
        value: normalizedValues.advancedMaxConsumeQuota,
      },
      {
        key: 'checkin_setting.advanced_min_quota',
        value: normalizedValues.advancedMinQuota,
      },
      {
        key: 'checkin_setting.advanced_max_quota',
        value: normalizedValues.advancedMaxQuota,
      },
      {
        key: 'checkin_setting.advanced_reward_bands',
        value: stringifyBandRows(normalizedValues.advancedRewardBands),
      },
      {
        key: 'checkin_setting.tiers',
        value: tiersStorageValue,
      },
      {
        key: 'checkin_setting.min_interval_hours',
        value: normalizedValues.minIntervalHours,
      },
      {
        key: 'checkin_setting.weekly_reward_cap_quota',
        value: normalizedValues.weeklyRewardCapQuota,
      },
      {
        key: 'checkin_setting.daily_reward_budget_ratio',
        value: normalizedValues.dailyRewardBudgetRatio,
      },
      {
        key: 'checkin_setting.reward_rule',
        value: normalizedValues.rewardRule,
      },
      {
        key: 'checkin_setting.soft_pity_probabilities',
        value: softPityStorageValue,
      },
      {
        key: 'checkin_setting.milestone_rewards',
        value: milestoneRewardsStorageValue,
      },
      {
        key: 'checkin_setting.makeup_enabled',
        value: normalizedValues.makeupEnabled,
      },
      {
        key: 'checkin_setting.makeup_grant_interval_day',
        value: normalizedValues.makeupGrantIntervalDay,
      },
      {
        key: 'checkin_setting.makeup_grant_count',
        value: normalizedValues.makeupGrantCount,
      },
      {
        key: 'checkin_setting.makeup_grant_rules',
        value: makeupGrantRulesStorageValue,
      },
      {
        key: 'checkin_setting.makeup_max_backfill_days',
        value: normalizedValues.makeupMaxBackfillDays,
      },
    ]

    const changedUpdates = updates.filter((update) => {
      const defaultValue = (() => {
        switch (update.key) {
          case 'checkin_setting.enabled':
            return normalizedDefaults.enabled
          case 'lottery_setting.enabled':
            return normalizedDefaults.lotteryEnabled
          case 'lottery_setting.basic_tier_multiplier':
            return normalizedDefaults.lotteryBasicTierMultiplier
          case 'lottery_setting.medium_tier_multiplier':
            return normalizedDefaults.lotteryMediumTierMultiplier
          case 'lottery_setting.advanced_tier_multiplier':
            return normalizedDefaults.lotteryAdvancedTierMultiplier
          case 'checkin_setting.entry_min_balance_quota':
            return normalizedDefaults.entryMinBalanceQuota
          case 'checkin_setting.entry_max_balance_quota':
            return normalizedDefaults.entryMaxBalanceQuota
          case 'checkin_setting.entry_min_consume_quota':
            return normalizedDefaults.entryMinConsumeQuota
          case 'checkin_setting.entry_max_consume_quota':
            return normalizedDefaults.entryMaxConsumeQuota
          case 'checkin_setting.entry_min_quota':
            return normalizedDefaults.entryMinQuota
          case 'checkin_setting.entry_max_quota':
            return normalizedDefaults.entryMaxQuota
          case 'checkin_setting.entry_reward_bands':
            return stringifyBandRows(normalizedDefaults.entryRewardBands)
          case 'checkin_setting.min_quota':
            return normalizedDefaults.minQuota
          case 'checkin_setting.max_quota':
            return normalizedDefaults.maxQuota
          case 'checkin_setting.basic_min_balance_quota':
            return normalizedDefaults.basicMinBalanceQuota
          case 'checkin_setting.basic_max_balance_quota':
            return normalizedDefaults.basicMaxBalanceQuota
          case 'checkin_setting.basic_min_consume_quota':
            return normalizedDefaults.basicMinConsumeQuota
          case 'checkin_setting.basic_max_consume_quota':
            return normalizedDefaults.basicMaxConsumeQuota
          case 'checkin_setting.basic_reward_bands':
            return stringifyBandRows(normalizedDefaults.basicRewardBands)
          case 'checkin_setting.advanced_enabled':
            return normalizedDefaults.advancedEnabled
          case 'checkin_setting.advanced_min_balance_quota':
            return normalizedDefaults.advancedMinBalanceQuota
          case 'checkin_setting.advanced_max_balance_quota':
            return normalizedDefaults.advancedMaxBalanceQuota
          case 'checkin_setting.advanced_min_consume_quota':
            return normalizedDefaults.advancedMinConsumeQuota
          case 'checkin_setting.advanced_max_consume_quota':
            return normalizedDefaults.advancedMaxConsumeQuota
          case 'checkin_setting.advanced_min_quota':
            return normalizedDefaults.advancedMinQuota
          case 'checkin_setting.advanced_max_quota':
            return normalizedDefaults.advancedMaxQuota
          case 'checkin_setting.advanced_reward_bands':
            return stringifyBandRows(normalizedDefaults.advancedRewardBands)
          case 'checkin_setting.tiers':
            return compactCheckinTiers(normalizedDefaults.tiers)
          case 'checkin_setting.min_interval_hours':
            return normalizedDefaults.minIntervalHours
          case 'checkin_setting.weekly_reward_cap_quota':
            return normalizedDefaults.weeklyRewardCapQuota
          case 'checkin_setting.daily_reward_budget_ratio':
            return normalizedDefaults.dailyRewardBudgetRatio
          case 'checkin_setting.reward_rule':
            return normalizedDefaults.rewardRule
          case 'checkin_setting.soft_pity_probabilities':
            return compactSoftPityProbabilities(
              normalizedDefaults.softPityProbabilities
            )
          case 'checkin_setting.milestone_rewards':
            return compactMilestoneRewards(normalizedDefaults.milestoneRewards)
          case 'checkin_setting.makeup_enabled':
            return normalizedDefaults.makeupEnabled
          case 'checkin_setting.makeup_grant_interval_day':
            return normalizedDefaults.makeupGrantIntervalDay
          case 'checkin_setting.makeup_grant_count':
            return normalizedDefaults.makeupGrantCount
          case 'checkin_setting.makeup_grant_rules':
            return JSON.stringify(
              parseMakeupGrantRules(normalizedDefaults.makeupGrantRules)
                .value ?? DEFAULT_MAKEUP_GRANT_RULES
            )
          case 'checkin_setting.makeup_max_backfill_days':
            return normalizedDefaults.makeupMaxBackfillDays
          default:
            return undefined
        }
      })()
      return update.value !== defaultValue
    })

    if (changedUpdates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const update of changedUpdates) {
      await updateOption.mutateAsync(update)
    }

    form.reset(normalizedValues)
  }

  return (
    <SettingsSection
      title={t('Check-in Settings')}
      description={t(
        'Configure daily-consumption-gated check-in rewards for users'
      )}
    >
      <Form {...form}>
        <form
          onSubmit={form.handleSubmit(onSubmit)}
          autoComplete='off'
          className='space-y-6'
        >
          <FormField
            control={form.control}
            name='enabled'
            render={({ field }) => (
              <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                <div className='space-y-0.5'>
                  <FormLabel className='text-base'>
                    {t('Enable check-in feature')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      'Allow users to check in after meeting today consumption thresholds'
                    )}
                  </FormDescription>
                </div>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    disabled={updateOption.isPending || isSubmitting}
                  />
                </FormControl>
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='lotteryEnabled'
            render={({ field }) => (
              <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                <div className='space-y-0.5'>
                  <FormLabel className='text-base'>
                    {t('Enable lottery feature')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      'Show the lottery module and allow users to participate'
                    )}
                  </FormDescription>
                </div>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    disabled={updateOption.isPending || isSubmitting}
                  />
                </FormControl>
              </FormItem>
            )}
          />

          <div className='grid gap-4 md:grid-cols-3'>
            <FormField
              control={form.control}
              name='lotteryBasicTierMultiplier'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Lottery low tier multiplier')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0.01}
                      max={100}
                      step='0.01'
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Multiplier applied to low-tier lottery rewards.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='lotteryMediumTierMultiplier'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Lottery medium tier multiplier')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0.01}
                      max={100}
                      step='0.01'
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Multiplier applied to medium-tier lottery rewards.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='lotteryAdvancedTierMultiplier'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Lottery high tier multiplier')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0.01}
                      max={100}
                      step='0.01'
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Multiplier applied to high-tier lottery rewards.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          {enabled && (
            <>
              <div className='grid gap-6 md:grid-cols-3'>
                <FormField
                  control={form.control}
                  name='minIntervalHours'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Check-in cooldown hours')}</FormLabel>
                      <FormControl>
                        <Input type='number' min={0} step='1' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='weeklyRewardCapQuota'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        {t('Weekly reward cap quota (0 means unlimited)')}
                      </FormLabel>
                      <FormControl>
                        <Input type='number' min={0} step='0.01' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='dailyRewardBudgetRatio'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        {t('Daily site reward budget ratio')}
                      </FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          max={1}
                          step='0.01'
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Daily check-in reward pool equals today site consumption multiplied by this ratio. Use 0 to disable.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='rewardRule'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Reward rule')}</FormLabel>
                      <Select
                        value={field.value}
                        onValueChange={(value) => {
                          if (value !== null) {
                            field.onChange(value as CheckinRewardRule)
                          }
                        }}
                      >
                        <FormControl>
                          <SelectTrigger className='w-full'>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent>
                          {checkinRewardRuleOptions.map((option) => (
                            <SelectItem key={option.value} value={option.value}>
                              {t(option.labelKey)}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <CheckinTierVisualEditor
                tiers={visualTiers}
                disabled={!enabled || updateOption.isPending || isSubmitting}
                onChange={setVisualTiers}
                t={t}
              />

              <div className='rounded-lg border border-sky-500/30 bg-sky-500/5 p-4'>
                <div className='text-sm font-medium'>
                  {t('Active check-in tier mode')}
                </div>
                <div className='text-muted-foreground mt-1 text-sm'>
                  {t(
                    'Dynamic check-in tiers are active because checkin_setting.tiers contains entries. The legacy three-tier fields below are compatibility fallback only.'
                  )}
                </div>
              </div>

              <MilestoneRewardsVisualEditor
                rewards={visualMilestoneRewards}
                disabled={!enabled || updateOption.isPending || isSubmitting}
                onChange={setVisualMilestoneRewards}
                t={t}
              />

              <SoftPityProbabilitiesVisualEditor
                probabilities={visualSoftPityProbabilities}
                disabled={!enabled || updateOption.isPending || isSubmitting}
                onChange={setVisualSoftPityProbabilities}
                t={t}
              />

              <div className='space-y-4 rounded-lg border p-4'>
                <FormField
                  control={form.control}
                  name='makeupEnabled'
                  render={({ field }) => (
                    <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                      <div className='space-y-0.5'>
                        <FormLabel>{t('Enable makeup cards')}</FormLabel>
                        <FormDescription>
                          {t(
                            'Makeup check-ins keep streak progress but do not grant daily check-in rewards.'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                          disabled={updateOption.isPending || isSubmitting}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                <div className='grid gap-4 md:grid-cols-3'>
                  <FormField
                    control={form.control}
                    name='makeupGrantIntervalDay'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Makeup card grant interval days')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={0}
                            max={365}
                            step='1'
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='makeupGrantCount'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Makeup cards granted each interval')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={0}
                            max={100}
                            step='1'
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='makeupMaxBackfillDays'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Maximum makeup backfill days')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            max={3650}
                            step='1'
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </div>
              </div>

              <MakeupGrantRulesVisualEditor
                rules={visualMakeupGrantRules}
                disabled={
                  !enabled ||
                  !makeupEnabled ||
                  updateOption.isPending ||
                  isSubmitting
                }
                onChange={setVisualMakeupGrantRules}
                t={t}
              />

              <div className='rounded-lg border p-4'>
                <div className='space-y-1'>
                  <div className='text-sm font-medium'>
                    {t('Independent wheel unlock rule')}
                  </div>
                  <div className='text-muted-foreground text-sm'>
                    {t(
                      'Wheel is a separate welfare feature. It does not participate in check-in soft pity, and it is permanently unlocked after the first 30 consecutive valid check-ins.'
                    )}
                  </div>
                  <div className='text-muted-foreground text-sm'>
                    {t(
                      'Balance thresholds below control lottery tier qualification, while daily consumption thresholds control whether a check-in can be triggered that day.'
                    )}
                  </div>
                </div>
              </div>
              <Accordion multiple className='space-y-3'>
                <AccordionItem
                  value='legacy-tiers'
                  className='rounded-lg border px-4'
                >
                  <AccordionTrigger>
                    <div className='space-y-1 text-left'>
                      <div>{t('Legacy three-tier fallback settings')}</div>
                      <div className='text-muted-foreground text-xs font-normal'>
                        {t(
                          'Only used when the dynamic check-in tiers JSON is empty.'
                        )}
                      </div>
                    </div>
                  </AccordionTrigger>
                  <AccordionContent className='pb-4'>
                    <LegacyTierCompatibilityFields
                      form={form}
                      enabled={enabled}
                      disabled={!enabled || updateOption.isPending || isSubmitting}
                      t={t}
                    />
                  </AccordionContent>
                </AccordionItem>

                <AccordionItem
                  value='checkin-json'
                  className='rounded-lg border px-4'
                >
                  <AccordionTrigger>
                    <div className='space-y-1 text-left'>
                      <div>{t('Advanced check-in JSON options')}</div>
                      <div className='text-muted-foreground text-xs font-normal'>
                        {t(
                          'Raw JSON is for advanced compatibility edits. Most settings should be changed in the visual fields above.'
                        )}
                      </div>
                    </div>
                  </AccordionTrigger>
                  <AccordionContent className='space-y-4 pb-4'>
                    <div className='grid gap-4 lg:grid-cols-2'>
                      <FormField
                        control={form.control}
                        name='tiers'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('Check-in tiers JSON')}</FormLabel>
                            <FormControl>
                              <Textarea
                                rows={8}
                                spellCheck={false}
                                className='max-h-72 resize-y overflow-auto font-mono text-xs'
                                placeholder='[{"tier":"basic","tier_name":"基础签到","enabled":true}]'
                                {...field}
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'Configure any number of check-in tiers. Amount fields use the current billing amount unit shown in the admin panel.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />

                      <FormField
                        control={form.control}
                        name='softPityProbabilities'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>
                              {t('Soft pity probabilities JSON')}
                            </FormLabel>
                            <FormControl>
                              <Textarea
                                rows={8}
                                spellCheck={false}
                                className='max-h-72 resize-y overflow-auto font-mono text-xs'
                                placeholder='[0.05, 0.05, 0.1, 0.15, 0.25, 0.4, 0.6, 0.8, 0.95, 1]'
                                {...field}
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'Use a JSON array. Index N means the top-reward hit probability after N consecutive misses. Values must be between 0 and 1, and the final item must be 1.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    </div>

                    <div className='grid gap-4 lg:grid-cols-2'>
                      <FormField
                        control={form.control}
                        name='milestoneRewards'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('Milestone rewards JSON')}</FormLabel>
                            <FormControl>
                              <Textarea
                                rows={8}
                                spellCheck={false}
                                className='max-h-72 resize-y overflow-auto font-mono text-xs'
                                placeholder='[{"days":7,"reward_ratio":0.01,"reward_cap_quota":5}]'
                                {...field}
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'Use a JSON array of milestone objects: days, reward_ratio, reward_cap_quota. Reward cap uses the current billing amount unit shown in the admin panel.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />

                      <FormField
                        control={form.control}
                        name='makeupGrantRules'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>
                              {t('Makeup card milestone grant rules')}
                            </FormLabel>
                            <FormControl>
                              <Textarea
                                rows={8}
                                spellCheck={false}
                                className='max-h-72 resize-y overflow-auto font-mono text-xs'
                                {...field}
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'Use a JSON array: days is the continuous check-in day, count is the number of makeup cards granted. Example: [{"days":20,"count":1},{"days":30,"count":2}].'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    </div>
                  </AccordionContent>
                </AccordionItem>
              </Accordion>
            </>
          )}

          <Button
            type='submit'
            disabled={!isDirty || updateOption.isPending || isSubmitting}
          >
            {updateOption.isPending || isSubmitting
              ? t('Saving...')
              : t('Save check-in settings')}
          </Button>
        </form>
      </Form>
    </SettingsSection>
  )
}
