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
import type { LocalizedTextValue } from '@/lib/localized-text'
import { resolveLocalizedText } from '@/lib/localized-text'
import type { BillingUsageFieldSchema, BillingUsageSchema } from '../types'

/** Type of one `usageSchema` field, as the billing table names it. */
export function usageTypeLabelKey(
  type: BillingUsageFieldSchema['type']
): string {
  if (type === 'number') return 'Number'
  if (type === 'boolean') return 'Boolean'
  return 'Enum'
}

/** Unit of one `usageSchema` field; a count may carry its own label. */
export function usageUnitLabel(
  definition: BillingUsageFieldSchema | undefined,
  language: string,
  fallback: string
): string {
  if (definition?.unit === 'second') return fallback
  if (definition?.unit === 'count') {
    return resolveLocalizedText(definition.unitLabel, language) || fallback
  }
  return fallback
}

/** A localized label of an enum value, or the value itself when none fits. */
export function usageEnumLabel(
  definition: BillingUsageFieldSchema | undefined,
  value: string,
  language: string
): string {
  const label: LocalizedTextValue | undefined = definition?.enumLabels?.[value]
  return resolveLocalizedText(label, language) || value
}

export type { BillingUsageSchema }
