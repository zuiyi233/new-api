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

export const SUBSCRIPTION_CODE_STATUS = {
  ENABLED: 1,
  DISABLED: 2,
  USED: 3,
} as const

export const SUBSCRIPTION_CODE_STATUS_VALUES = ['1', '2', '3'] as const

export const SUBSCRIPTION_CODE_STATUSES: Record<
  number,
  {
    labelKey: string
    value: number
    variant: 'success' | 'red' | 'warning' | 'neutral'
    showDot: boolean
  }
> = {
  [SUBSCRIPTION_CODE_STATUS.ENABLED]: {
    labelKey: 'Enabled',
    variant: 'success',
    value: SUBSCRIPTION_CODE_STATUS.ENABLED,
    showDot: true,
  },
  [SUBSCRIPTION_CODE_STATUS.DISABLED]: {
    labelKey: 'Disabled',
    variant: 'red',
    value: SUBSCRIPTION_CODE_STATUS.DISABLED,
    showDot: true,
  },
  [SUBSCRIPTION_CODE_STATUS.USED]: {
    labelKey: 'Used',
    variant: 'neutral',
    value: SUBSCRIPTION_CODE_STATUS.USED,
    showDot: true,
  },
} as const

export const SUBSCRIPTION_CODE_FILTER_AVAILABILITY = {
  AVAILABLE: 'available',
  EXHAUSTED: 'exhausted',
  EXPIRED: 'expired',
  DISABLED: 'disabled',
} as const

export const SUBSCRIPTION_CODE_VALIDATION = {
  NAME_MIN_LENGTH: 1,
  NAME_MAX_LENGTH: 50,
  COUNT_MIN: 1,
  COUNT_MAX: 1000,
} as const

export const ERROR_MESSAGES = {
  UNEXPECTED: 'An unexpected error occurred',
  LOAD_FAILED: 'Failed to load subscription codes',
  SEARCH_FAILED: 'Failed to search subscription codes',
  CREATE_FAILED: 'Failed to create subscription code',
  UPDATE_FAILED: 'Failed to update subscription code',
  DELETE_FAILED: 'Failed to delete subscription code',
  BATCH_DELETE_FAILED: 'Failed to batch delete subscription codes',
  BATCH_STATUS_FAILED: 'Failed to batch update subscription code status',
  IMPORT_FAILED: 'Failed to import subscription codes',
  NAME_LENGTH_INVALID: 'Name must be between {{min}} and {{max}} characters',
  COUNT_INVALID: 'Count must be between {{min}} and {{max}}',
} as const

export const SUCCESS_MESSAGES = {
  SUBSCRIPTION_CODE_CREATED: 'Subscription code created successfully',
  SUBSCRIPTION_CODE_UPDATED: 'Subscription code updated successfully',
  SUBSCRIPTION_CODE_DELETED: 'Subscription code deleted successfully',
  SUBSCRIPTION_CODE_ENABLED: 'Subscription code enabled successfully',
  SUBSCRIPTION_CODE_DISABLED: 'Subscription code disabled successfully',
  BATCH_DELETED: 'Selected subscription codes deleted successfully',
  BATCH_STATUS_UPDATED: 'Batch status updated successfully',
  IMPORT_SUCCESS: 'Subscription codes imported successfully',
} as const

export const subscriptionCodesSearchSchema = z.object({
  page: z.number().optional().catch(1),
  pageSize: z.number().optional().catch(10),
  filter: z.string().optional().catch(''),
  status: z
    .array(z.enum(SUBSCRIPTION_CODE_STATUS_VALUES))
    .optional()
    .catch([]),
  channel: z.array(z.string()).optional().catch([]),
})

export type SubscriptionCodesSearch = z.infer<
  typeof subscriptionCodesSearchSchema
>

export function getSubscriptionCodeStatusOptions(t: TFunction) {
  return Object.values(SUBSCRIPTION_CODE_STATUSES).map((config) => ({
    label: t(config.labelKey),
    value: String(config.value),
  }))
}

export function getSubscriptionCodeFormErrorMessages(t: TFunction) {
  return {
    NAME_LENGTH_INVALID: t(ERROR_MESSAGES.NAME_LENGTH_INVALID, {
      min: SUBSCRIPTION_CODE_VALIDATION.NAME_MIN_LENGTH,
      max: SUBSCRIPTION_CODE_VALIDATION.NAME_MAX_LENGTH,
    }),
    COUNT_INVALID: t(ERROR_MESSAGES.COUNT_INVALID, {
      min: SUBSCRIPTION_CODE_VALIDATION.COUNT_MIN,
      max: SUBSCRIPTION_CODE_VALIDATION.COUNT_MAX,
    }),
  }
}
