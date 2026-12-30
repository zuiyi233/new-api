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

import type { TokenUsageQueryParams, TokenUsageResponse } from './types'

// ============================================================================
// Token Usage APIs
// ============================================================================

/**
 * Fetch the token-usage aggregate (totals, time series, channel and model
 * breakdowns). Admins hit the global endpoint; regular users hit the
 * self-scoped one, which returns no channel breakdown.
 */
export async function getTokenUsage(
  params: TokenUsageQueryParams,
  isAdmin = false
): Promise<TokenUsageResponse> {
  const endpoint = isAdmin
    ? '/api/log/token-usage'
    : '/api/log/self/token-usage'
  // skipBusinessError keeps the shared interceptor from toasting business
  // failures: the page renders the server's validation message inline and keeps
  // it visible, which a transient toast cannot do.
  const res = await api.get<TokenUsageResponse>(endpoint, {
    params,
    skipBusinessError: true,
  })
  return res.data
}
