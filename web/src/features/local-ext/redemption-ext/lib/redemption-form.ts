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
import type { TFunction } from 'i18next'
import { z } from 'zod'

import { parseQuotaFromDollars, quotaUnitsToEditableAmount } from '@/lib/format'

import {
  REDEMPTION_VALIDATION,
  getRedemptionFormErrorMessages,
} from '../constants'
import type { Redemption, RedemptionFormData } from '../types'

const ALLOWED_BENEFIT_TYPES = [
  'quota',
  'concurrency_stack',
  'concurrency_override',
  'mixed',
  'makeup_card',
] as const

function normalizeBenefitType(value?: string): string {
  if (
    value &&
    (ALLOWED_BENEFIT_TYPES as readonly string[]).includes(value)
  ) {
    return value
  }
  return 'quota'
}

export function getRedemptionFormSchema(t: TFunction) {
  const msg = getRedemptionFormErrorMessages(t)
  return z
    .object({
      name: z
        .string()
        .max(REDEMPTION_VALIDATION.NAME_MAX_LENGTH, msg.NAME_LENGTH_INVALID),
      quota_dollars: z.number().min(0, t('Benefit amount must be a positive number')),
      expired_time: z.date().optional(),
      count: z
        .number()
        .min(REDEMPTION_VALIDATION.COUNT_MIN, msg.COUNT_INVALID)
        .max(REDEMPTION_VALIDATION.COUNT_MAX, msg.COUNT_INVALID)
        .optional(),
      benefit_type: z.string().default('quota'),
      concurrency_mode: z.string().default('stack'),
      concurrency_value: z.number().min(0).default(0),
      benefit_expires_at: z.date().optional(),
      key: z.string().optional(),
      batch_no: z.string().optional(),
      campaign_name: z.string().optional(),
      channel: z.string().optional(),
      source_platform: z.string().optional(),
      external_order_no: z.string().optional(),
      notes: z.string().optional(),
    })
    .superRefine((data, ctx) => {
      if (data.benefit_type === 'makeup_card' && data.quota_dollars <= 0) {
        ctx.addIssue({
          code: 'custom',
          path: ['quota_dollars'],
          message: t('Makeup card count must be greater than 0'),
        })
      }
      if (
        (data.benefit_type === 'quota' || data.benefit_type === 'mixed') &&
        data.quota_dollars <= 0
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['quota_dollars'],
          message: t('Redemption quota must be greater than 0'),
        })
      }
      if (
        (data.benefit_type === 'concurrency_stack' ||
          data.benefit_type === 'concurrency_override' ||
          data.benefit_type === 'mixed') &&
        data.concurrency_value <= 0
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['concurrency_value'],
          message: t('Concurrency benefit value must be greater than 0'),
        })
      }
    })
}

export type RedemptionFormValues = {
  name: string
  quota_dollars: number
  expired_time?: Date
  count?: number
  benefit_type: string
  concurrency_mode: string
  concurrency_value: number
  benefit_expires_at?: Date
  key?: string
  batch_no?: string
  campaign_name?: string
  channel?: string
  source_platform?: string
  external_order_no?: string
  notes?: string
}

export const REDEMPTION_FORM_DEFAULT_VALUES: RedemptionFormValues = {
  name: '',
  quota_dollars: 10,
  expired_time: undefined,
  count: 1,
  benefit_type: 'quota',
  concurrency_mode: 'stack',
  concurrency_value: 0,
  benefit_expires_at: undefined,
  key: '',
  batch_no: '',
  campaign_name: '',
  channel: '',
  source_platform: '',
  external_order_no: '',
  notes: '',
}

export function transformFormDataToPayload(
  data: RedemptionFormValues
): RedemptionFormData {
  const benefitType = normalizeBenefitType(data.benefit_type)
  const includesConcurrency =
    benefitType === 'concurrency_stack' ||
    benefitType === 'concurrency_override' ||
    benefitType === 'mixed'
  const isMakeupCard = benefitType === 'makeup_card'

  return {
    name: data.name.trim() || 'Redemption code',
    quota: isMakeupCard
      ? Math.max(0, Math.floor(data.quota_dollars))
      : parseQuotaFromDollars(data.quota_dollars),
    expired_time: data.expired_time
      ? Math.floor(data.expired_time.getTime() / 1000)
      : 0,
    count: data.count || 1,
    benefit_type: benefitType,
    concurrency_mode: includesConcurrency ? data.concurrency_mode : '',
    concurrency_value: includesConcurrency ? data.concurrency_value : 0,
    benefit_expires_at:
      includesConcurrency && data.benefit_expires_at
        ? Math.floor(data.benefit_expires_at.getTime() / 1000)
        : 0,
    key: data.key?.trim() || '',
    batch_no: data.batch_no?.trim() || '',
    campaign_name: data.campaign_name?.trim() || '',
    channel: data.channel?.trim() || '',
    source_platform: data.source_platform?.trim() || '',
    external_order_no: data.external_order_no?.trim() || '',
    notes: data.notes?.trim() || '',
  }
}

export function transformRedemptionToFormDefaults(
  redemption: Redemption
): RedemptionFormValues {
  const benefitType = normalizeBenefitType(redemption.benefit_type)
  return {
    name: redemption.name,
    quota_dollars:
      benefitType === 'makeup_card'
        ? redemption.quota
        : quotaUnitsToEditableAmount(redemption.quota),
    expired_time:
      redemption.expired_time > 0
        ? new Date(redemption.expired_time * 1000)
        : undefined,
    count: 1,
    benefit_type: benefitType,
    concurrency_mode:
      redemption.concurrency_mode ||
      (benefitType === 'concurrency_override' ? 'override' : 'stack'),
    concurrency_value: redemption.concurrency_value || 0,
    benefit_expires_at:
      redemption.benefit_expires_at && redemption.benefit_expires_at > 0
        ? new Date(redemption.benefit_expires_at * 1000)
        : undefined,
    key: redemption.key || '',
    batch_no: redemption.batch_no || '',
    campaign_name: redemption.campaign_name || '',
    channel: redemption.channel || '',
    source_platform: redemption.source_platform || '',
    external_order_no: redemption.external_order_no || '',
    notes: redemption.notes || '',
  }
}
