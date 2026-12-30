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
import type { ApiResponse, Redemption } from '../types'

export type RedemptionDetailStatus = 'idle' | 'loading' | 'ready' | 'error'

export type RedemptionDetailResult = {
  apply: boolean
  ok: boolean
}

export function resolveRedemptionDetailResult(params: {
  ignored: boolean
  requestedId: number
  activeId: number | undefined
  result: ApiResponse<Redemption> | undefined
}): RedemptionDetailResult {
  if (params.ignored) {
    return { apply: false, ok: false }
  }
  if (params.activeId === undefined || params.requestedId !== params.activeId) {
    return { apply: false, ok: false }
  }
  if (
    !params.result ||
    !params.result.success ||
    !params.result.data ||
    params.result.data.id !== params.requestedId
  ) {
    return { apply: true, ok: false }
  }
  return { apply: true, ok: true }
}

export function canSubmitRedemptionUpdate(params: {
  isUpdate: boolean
  status: RedemptionDetailStatus
  loadedId: number | undefined
  rowId: number | undefined
}): boolean {
  if (!params.isUpdate) {
    return true
  }
  return (
    params.status === 'ready' &&
    params.loadedId !== undefined &&
    params.loadedId === params.rowId
  )
}

export function redemptionQuotaForSubmit(params: {
  quotaDirty: boolean
  baseQuota: number
  loadedQuota: number | undefined
  isUpdate: boolean
  status: RedemptionDetailStatus
  loadedId: number | undefined
  rowId: number | undefined
}): number | null {
  if (!canSubmitRedemptionUpdate(params)) {
    return null
  }
  if (!params.isUpdate) {
    return params.baseQuota
  }
  return params.quotaDirty
    ? params.baseQuota
    : (params.loadedQuota ?? params.baseQuota)
}
