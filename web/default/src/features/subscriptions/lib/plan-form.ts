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
import type { ProductEntitlements, SubscriptionPlan, PlanPayload } from '../types'

function parseProductEntitlementsJSON(raw?: string): ProductEntitlements {
  const value = String(raw || '').trim()
  if (!value) return {}
  try {
    const parsed = JSON.parse(value)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as ProductEntitlements)
      : {}
  } catch {
    return {}
  }
}

function numberFromEntitlement(value: unknown): number {
  const num = Number(value || 0)
  return Number.isFinite(num) && num > 0 ? num : 0
}

function boolFromEntitlement(value: unknown): boolean {
  return value === true
}

function featuresFromEntitlement(value: unknown): string {
  if (!Array.isArray(value)) return ''
  return value.map((item) => String(item).trim()).filter(Boolean).join('\n')
}

export function getPlanFormSchema(t: TFunction) {
  return z.object({
    title: z.string().min(1, t('Please enter plan title')),
    subtitle: z.string().optional(),
    price_amount: z.coerce.number().min(0, t('Please enter amount')),
    gift_quota_amount: z.coerce.number().min(0),
    duration_unit: z.enum(['year', 'month', 'day', 'hour', 'custom']),
    duration_value: z.coerce.number().min(1),
    custom_seconds: z.coerce.number().min(0).optional(),
    quota_reset_period: z.enum([
      'never',
      'daily',
      'weekly',
      'monthly',
      'custom',
    ]),
    quota_reset_custom_seconds: z.coerce.number().min(0).optional(),
    enabled: z.boolean(),
    sort_order: z.coerce.number(),
    allow_balance_pay: z.boolean(),
    allow_wallet_overflow: z.boolean(),
    max_purchase_per_user: z.coerce.number().min(0),
    total_amount: z.coerce.number().min(0),
    upgrade_group: z.string().optional(),
    downgrade_group: z.string().optional(),
    product_key: z.string().optional(),
    product_plan_key: z.string().optional(),
    backend_storage_quota_bytes: z.coerce.number().min(0),
    vector_memory_quota_bytes: z.coerce.number().min(0),
    max_projects: z.coerce.number().min(0),
    monthly_agent_runs: z.coerce.number().min(0),
    max_concurrent_runs: z.coerce.number().min(0),
    chapter_history_limit: z.coerce.number().min(0),
    priority_queue: z.boolean(),
    features_text: z.string().optional(),
    product_entitlements_json: z.string().optional(),
    stripe_price_id: z.string().optional(),
    creem_product_id: z.string().optional(),
    waffo_pancake_product_id: z.string().optional(),
  })
}

export type PlanFormValues = z.infer<ReturnType<typeof getPlanFormSchema>>

export const PLAN_FORM_DEFAULTS: PlanFormValues = {
  title: '',
  subtitle: '',
  price_amount: 0,
  gift_quota_amount: 0,
  duration_unit: 'month',
  duration_value: 1,
  custom_seconds: 0,
  quota_reset_period: 'never',
  quota_reset_custom_seconds: 0,
  enabled: true,
  sort_order: 0,
  allow_balance_pay: true,
  allow_wallet_overflow: true,
  max_purchase_per_user: 0,
  total_amount: 0,
  upgrade_group: '',
  downgrade_group: '',
  product_key: '',
  product_plan_key: '',
  backend_storage_quota_bytes: 0,
  vector_memory_quota_bytes: 0,
  max_projects: 0,
  monthly_agent_runs: 0,
  max_concurrent_runs: 0,
  chapter_history_limit: 0,
  priority_queue: false,
  features_text: '',
  product_entitlements_json: '',
  stripe_price_id: '',
  creem_product_id: '',
  waffo_pancake_product_id: '',
}

export function planToFormValues(plan: SubscriptionPlan): PlanFormValues {
  const entitlements = parseProductEntitlementsJSON(
    plan.product_entitlements_json
  )
  return {
    title: plan.title || '',
    subtitle: plan.subtitle || '',
    price_amount: Number(plan.price_amount || 0),
    gift_quota_amount: Number(plan.gift_quota_amount || 0),
    duration_unit: plan.duration_unit || 'month',
    duration_value: Number(plan.duration_value || 1),
    custom_seconds: Number(plan.custom_seconds || 0),
    quota_reset_period: plan.quota_reset_period || 'never',
    quota_reset_custom_seconds: Number(plan.quota_reset_custom_seconds || 0),
    enabled: plan.enabled !== false,
    sort_order: Number(plan.sort_order || 0),
    allow_balance_pay: plan.allow_balance_pay !== false,
    allow_wallet_overflow: plan.allow_wallet_overflow !== false,
    max_purchase_per_user: Number(plan.max_purchase_per_user || 0),
    total_amount: Number(plan.total_amount || 0),
    upgrade_group: plan.upgrade_group || '',
    downgrade_group: plan.downgrade_group || '',
    product_key: plan.product_key || '',
    product_plan_key: plan.product_plan_key || '',
    backend_storage_quota_bytes: numberFromEntitlement(
      entitlements.backend_storage_quota_bytes
    ),
    vector_memory_quota_bytes: numberFromEntitlement(
      entitlements.vector_memory_quota_bytes
    ),
    max_projects: numberFromEntitlement(entitlements.max_projects),
    monthly_agent_runs: numberFromEntitlement(
      entitlements.monthly_agent_runs
    ),
    max_concurrent_runs: numberFromEntitlement(
      entitlements.max_concurrent_runs
    ),
    chapter_history_limit: numberFromEntitlement(
      entitlements.chapter_history_limit
    ),
    priority_queue: boolFromEntitlement(entitlements.priority_queue),
    features_text: featuresFromEntitlement(entitlements.features),
    product_entitlements_json: plan.product_entitlements_json || '',
    stripe_price_id: plan.stripe_price_id || '',
    creem_product_id: plan.creem_product_id || '',
    waffo_pancake_product_id: plan.waffo_pancake_product_id || '',
  }
}

export function formValuesToPlanPayload(values: PlanFormValues): PlanPayload {
  const entitlementOverrides = parseProductEntitlementsJSON(
    values.product_entitlements_json
  )
  const features = String(values.features_text || '')
    .split('\n')
    .map((item) => item.trim())
    .filter(Boolean)
  const entitlementFields: ProductEntitlements = {
    ...entitlementOverrides,
  }
  const setNumber = (key: keyof ProductEntitlements, value: number) => {
    if (Number(value || 0) > 0) entitlementFields[key] = Number(value)
    else delete entitlementFields[key]
  }
  setNumber('backend_storage_quota_bytes', values.backend_storage_quota_bytes)
  setNumber('vector_memory_quota_bytes', values.vector_memory_quota_bytes)
  setNumber('max_projects', values.max_projects)
  setNumber('monthly_agent_runs', values.monthly_agent_runs)
  setNumber('max_concurrent_runs', values.max_concurrent_runs)
  setNumber('chapter_history_limit', values.chapter_history_limit)
  entitlementFields.priority_queue = values.priority_queue
  if (features.length > 0) entitlementFields.features = features
  else delete entitlementFields.features

  const productEntitlementsJSON =
    Object.keys(entitlementFields).length > 0
      ? JSON.stringify(entitlementFields)
      : ''

  const {
    backend_storage_quota_bytes: _backendStorage,
    vector_memory_quota_bytes: _vectorMemory,
    max_projects: _maxProjects,
    monthly_agent_runs: _monthlyAgentRuns,
    max_concurrent_runs: _maxConcurrentRuns,
    chapter_history_limit: _chapterHistory,
    priority_queue: _priorityQueue,
    features_text: _featuresText,
    product_entitlements_json: _rawEntitlements,
    ...planValues
  } = values

  return {
    plan: {
      ...planValues,
      price_amount: Number(planValues.price_amount || 0),
      gift_quota_amount: Number(planValues.gift_quota_amount || 0),
      currency: 'USD',
      duration_value: Number(planValues.duration_value || 0),
      custom_seconds: Number(planValues.custom_seconds || 0),
      quota_reset_period: planValues.quota_reset_period || 'never',
      quota_reset_custom_seconds:
        planValues.quota_reset_period === 'custom'
          ? Number(planValues.quota_reset_custom_seconds || 0)
          : 0,
      sort_order: Number(planValues.sort_order || 0),
      max_purchase_per_user: Number(planValues.max_purchase_per_user || 0),
      total_amount: Number(planValues.total_amount || 0),
      upgrade_group: planValues.upgrade_group || '',
      downgrade_group: planValues.downgrade_group || '',
      product_key: planValues.product_key?.trim() || '',
      product_plan_key: planValues.product_plan_key?.trim() || '',
      product_entitlements_json: productEntitlementsJSON,
    },
  }
}
