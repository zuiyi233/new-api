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
export interface LegalDocumentLink {
  key: string
  href: string
  labelKey: string
}

interface LegalStatus {
  data?: Record<string, unknown>
  [key: string]: unknown
}

const LEGAL_DOCUMENTS = [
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
  {
    key: 'refund-policy',
    href: '/refund-policy',
    labelKey: 'Recharge, Balance and Refund Rules',
    statusKey: 'refund_policy_enabled',
  },
  {
    key: 'usage-policy',
    href: '/usage-policy',
    labelKey: 'API Usage and Content Safety Policy',
    statusKey: 'usage_policy_enabled',
  },
  {
    key: 'service-specific-terms',
    href: '/service-specific-terms',
    labelKey: 'Model and Upstream Service Notices',
    statusKey: 'service_specific_terms_enabled',
  },
] as const

export function getEnabledLegalDocuments(
  status?: LegalStatus | null
): LegalDocumentLink[] {
  if (!status) return []
  return LEGAL_DOCUMENTS.filter((document) => {
    const enabled =
      status[document.statusKey] ?? status.data?.[document.statusKey]
    return enabled === true
  }).map((document) => ({
    key: document.key,
    href: document.href,
    labelKey: document.labelKey,
  }))
}
