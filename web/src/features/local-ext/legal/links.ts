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
import { useMemo } from 'react'

import { useStatus } from '@/hooks/use-status'

import { EMPTY_LEGAL_ENABLED_STATUS, getLegalEnabled } from './api'
import type { LegalEnabledStatus } from './types'

export interface LegalDocumentLink {
  key: string
  href: string
  labelKey: string
}

interface LegalStatus {
  data?: Record<string, unknown>
  [key: string]: unknown
}

export const LEGAL_ENABLED_QUERY_KEY = ['ext-legal-enabled'] as const

const STATUS_LEGAL_DOCUMENTS = [
  {
    key: 'user-agreement',
    href: '/user-agreement',
    labelKey: 'User Agreement',
    statusKey: 'user_agreement_enabled',
  },
  {
    key: 'privacy-policy',
    href: '/privacy-policy',
    labelKey: 'Privacy Policy',
    statusKey: 'privacy_policy_enabled',
  },
] as const

const LOCAL_LEGAL_DOCUMENTS = [
  {
    key: 'refund-policy',
    href: '/refund-policy',
    labelKey: 'Recharge, Balance and Refund Rules',
    enabledKey: 'refund_policy',
  },
  {
    key: 'usage-policy',
    href: '/usage-policy',
    labelKey: 'API Usage and Content Safety Policy',
    enabledKey: 'usage_policy',
  },
  {
    key: 'service-specific-terms',
    href: '/service-specific-terms',
    labelKey: 'Model and Upstream Service Notices',
    enabledKey: 'service_specific_terms',
  },
] as const

export function getEnabledLegalDocuments(
  status?: LegalStatus | null,
  enabled?: Partial<LegalEnabledStatus> | null
): LegalDocumentLink[] {
  return [
    ...STATUS_LEGAL_DOCUMENTS.filter((document) => {
      const value =
        status?.[document.statusKey] ?? status?.data?.[document.statusKey]
      return value === true
    }).map((document) => ({
      key: document.key,
      href: document.href,
      labelKey: document.labelKey,
    })),
    ...LOCAL_LEGAL_DOCUMENTS.filter(
      (document) => enabled?.[document.enabledKey] === true
    ).map((document) => ({
      key: document.key,
      href: document.href,
      labelKey: document.labelKey,
    })),
  ]
}

export function useEnabledLegalDocuments(): LegalDocumentLink[] {
  const { status } = useStatus()
  const enabledQuery = useQuery({
    queryKey: LEGAL_ENABLED_QUERY_KEY,
    queryFn: async () => {
      try {
        return await getLegalEnabled()
      } catch {
        return EMPTY_LEGAL_ENABLED_STATUS
      }
    },
    staleTime: 5 * 60 * 1000,
    retry: false,
    meta: { errorToast: false },
  })

  return useMemo(
    () => getEnabledLegalDocuments(status, enabledQuery.data),
    [status, enabledQuery.data]
  )
}
