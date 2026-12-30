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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  LegalApiResponse,
  LegalDocumentResponse,
  LegalDocuments,
  LegalDocumentsUpdate,
  LegalEnabledStatus,
} from './types'

export const EMPTY_LEGAL_ENABLED_STATUS: LegalEnabledStatus = {
  user_agreement: false,
  privacy_policy: false,
  refund_policy: false,
  usage_policy: false,
  service_specific_terms: false,
}

// These documents drop the client's global `Cache-Control: no-store` so the
// browser can keep an ETag and the server can answer 304, matching the
// upstream user-agreement and privacy-policy requests.
export async function getRefundPolicy(): Promise<LegalDocumentResponse> {
  const res = await api.get<LegalDocumentResponse>('/api/refund-policy', {
    headers: { 'Cache-Control': null },
  })
  return res.data
}

export async function getUsagePolicy(): Promise<LegalDocumentResponse> {
  const res = await api.get<LegalDocumentResponse>('/api/usage-policy', {
    headers: { 'Cache-Control': null },
  })
  return res.data
}

export async function getServiceSpecificTerms(): Promise<LegalDocumentResponse> {
  const res = await api.get<LegalDocumentResponse>(
    '/api/service-specific-terms',
    { headers: { 'Cache-Control': null } }
  )
  return res.data
}

export async function getLegalEnabled(): Promise<LegalEnabledStatus> {
  const res = await api.get<LegalApiResponse<LegalEnabledStatus>>(
    '/api/ext/legal/enabled',
    {
      skipAuthRefresh: true,
      skipErrorHandler: true,
    }
  )
  const payload = requireServerSuccess(res.data)
  return payload.data ?? EMPTY_LEGAL_ENABLED_STATUS
}

export async function getLegalDocuments(): Promise<LegalDocuments> {
  const res = await api.get<LegalApiResponse<LegalDocuments>>(
    '/api/ext/legal/documents'
  )
  const payload = requireServerSuccess(res.data)
  if (!payload.data) {
    throw new Error('Failed to load legal documents')
  }
  return payload.data
}

export async function updateLegalDocuments(
  documents: LegalDocumentsUpdate
): Promise<LegalDocuments> {
  const res = await api.put<LegalApiResponse<LegalDocuments>>(
    '/api/ext/legal/documents',
    documents
  )
  const payload = requireServerSuccess(res.data)
  if (!payload.data) {
    throw new Error('Failed to save legal documents')
  }
  return payload.data
}
