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
import { useQuery } from '@tanstack/react-query'
import { toIntlLocale } from '@/i18n/languages'
import { useTranslation } from 'react-i18next'
import { api } from '@/lib/api'
import { formatNumber } from '@/lib/format'

/** A task model price one plugin provider cannot charge, as the gateway reports it. */
export type ModelPricingIssue = {
  model_name: string
  plugin_key: string
  plugin_name: string
  reason: 'unconfigured' | 'incompatible' | 'stale'
}

/** Plain-language reason labels; the values are i18n keys. */
export const PRICING_ISSUE_REASONS: Record<
  ModelPricingIssue['reason'],
  string
> = {
  unconfigured: 'No price set',
  incompatible: 'The price uses usage the plugin no longer provides',
  stale: 'The plugin no longer offers this model',
}

/**
 * Nested under the system-options key, so every option save that invalidates
 * that key also refreshes the issues.
 */
export const MODEL_PRICING_ISSUES_QUERY_KEY = [
  'system-options',
  'model-pricing-issues',
] as const

type ModelPricingIssueResponse = {
  success: boolean
  message?: string
  data?: ModelPricingIssue[]
}

export async function getModelPricingIssues(): Promise<ModelPricingIssue[]> {
  const res = await api.get<ModelPricingIssueResponse>(
    '/api/option/model_pricing/issues'
  )
  return res.data.data ?? []
}

export function useModelPricingIssues(enabled = true) {
  return useQuery({
    queryKey: MODEL_PRICING_ISSUES_QUERY_KEY,
    queryFn: getModelPricingIssues,
    enabled,
  })
}

/** The number of task models whose price needs attention, for nav badges. */
export function useModelPricingIssueBadge(
  enabled: boolean
): string | undefined {
  const { i18n } = useTranslation()
  const issues = useModelPricingIssues(enabled).data ?? []
  const count = new Set(issues.map((issue) => issue.model_name)).size
  if (count === 0) return undefined
  return formatNumber(
    count,
    toIntlLocale(i18n.resolvedLanguage || i18n.language)
  )
}
