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
import {
  COMPENSATION_STATUSES,
  type CompensationEvidence,
  type CompensationTask,
} from './types'

export const DEFAULT_REVIEW_WARNING =
  "Upstream failures that were already refunded may not write a type=6 refund log. Verify the user's billing history before confirming any amount; this tool only credits wallet quota."

export function parseCompensationEvidence(
  raw?: string
): CompensationEvidence | null {
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as CompensationEvidence
    return parsed && typeof parsed === 'object' ? parsed : null
  } catch {
    return null
  }
}

export function getCompensationStatusMeta(status: string) {
  return (
    COMPENSATION_STATUSES.find((item) => item.value === status) ?? {
      value: status,
      labelKey: status || 'Unknown (manual check)',
      variant: 'neutral' as const,
    }
  )
}

export function canReviewCompensationTask(task: CompensationTask): boolean {
  return ['unverified_candidate', 'confirmed', 'failed'].includes(task.status)
}
