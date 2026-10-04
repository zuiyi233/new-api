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
import { z } from 'zod'
import type { TFunction } from 'i18next'
import { parseQuotaFromDollars, quotaUnitsToEditableAmount } from '@/lib/format'
import {
  REDEMPTION_VALIDATION,
  getRedemptionFormErrorMessages,
} from '../constants'
import { type RedemptionFormData, type Redemption } from '../types'

// ============================================================================
// Form Schema (use getRedemptionFormSchema(t) in components for i18n messages)
// ============================================================================

export function getRedemptionFormSchema(t: TFunction) {
  const msg = getRedemptionFormErrorMessages(t)
  return z.object({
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
    product_key: z.string().optional(),
    product_plan_key: z.string().optional(),
    product_entitlements_json: z.string().optional(),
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
  product_key?: string
  product_plan_key?: string
  product_entitlements_json?: string
}

// ============================================================================
// Form Defaults
// ============================================================================

export const REDEMPTION_FORM_DEFAULT_VALUES: RedemptionFormValues = {
  name: '',
  quota_dollars: 10,
  expired_time: undefined,
  count: 1,
  benefit_type: 'quota',
  concurrency_mode: 'stack',
  concurrency_value: 0,
  benefit_expires_at: undefined,
  product_key: 'novel_product',
  product_plan_key: 'creator',
  product_entitlements_json: '',
}

// ============================================================================
// Form Data Transformation
// ============================================================================

/**
 * Transform form data to API payload
 */
export function transformFormDataToPayload(
  data: RedemptionFormValues
): RedemptionFormData {
  const includesConcurrency =
    data.benefit_type === 'concurrency_stack' ||
    data.benefit_type === 'concurrency_override' ||
    data.benefit_type === 'mixed'

  const isMakeupCard = data.benefit_type === 'makeup_card'
  const isProductEntitlement = data.benefit_type === 'product_entitlement'
  const productPlanKey = data.product_plan_key?.trim() || 'creator'
  const name =
    data.name.trim() ||
    (isProductEntitlement
      ? `Miaowu ${productPlanKey} entitlement`
      : 'Redemption code')

  return {
    name,
    quota: isProductEntitlement
      ? 0
      : isMakeupCard
      ? Math.max(0, Math.floor(data.quota_dollars))
      : parseQuotaFromDollars(data.quota_dollars),
    expired_time: data.expired_time
      ? Math.floor(data.expired_time.getTime() / 1000)
      : 0,
    count: data.count || 1,
    benefit_type: data.benefit_type,
    concurrency_mode: includesConcurrency ? data.concurrency_mode : undefined,
    concurrency_value: includesConcurrency ? data.concurrency_value : 0,
    benefit_expires_at:
      (includesConcurrency || isProductEntitlement) && data.benefit_expires_at
        ? Math.floor(data.benefit_expires_at.getTime() / 1000)
        : 0,
    product_key: isProductEntitlement ? data.product_key?.trim() || 'novel_product' : '',
    product_plan_key: isProductEntitlement ? productPlanKey : '',
    product_entitlements_json: isProductEntitlement
      ? data.product_entitlements_json?.trim() || ''
      : '',
  }
}

/**
 * Transform redemption data to form defaults
 */
export function transformRedemptionToFormDefaults(
  redemption: Redemption
): RedemptionFormValues {
  const benefitType = redemption.benefit_type || 'quota'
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
    concurrency_mode: redemption.concurrency_mode || 'stack',
    concurrency_value: redemption.concurrency_value || 0,
    benefit_expires_at:
      redemption.benefit_expires_at && redemption.benefit_expires_at > 0
        ? new Date(redemption.benefit_expires_at * 1000)
        : undefined,
    product_key: redemption.product_key || 'novel_product',
    product_plan_key: redemption.product_plan_key || 'creator',
    product_entitlements_json: redemption.product_entitlements_json || '',
  }
}
