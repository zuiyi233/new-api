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
import { describe, expect, test } from 'vitest'

import type { ApiResponse, Redemption } from '../../types'
import {
  canSubmitRedemptionUpdate,
  redemptionQuotaForSubmit,
  resolveRedemptionDetailResult,
} from '../redemption-detail'
import {
  transformFormDataToPayload,
  transformRedemptionToFormDefaults,
} from '../redemption-form'

function makeRedemption(id: number, quota: number): Redemption {
  return {
    id,
    user_id: 0,
    name: 'r',
    key: 'k',
    status: 1,
    quota,
    created_time: 0,
    redeemed_time: 0,
    expired_time: 0,
    used_user_id: 0,
    benefit_type: 'quota',
    concurrency_mode: '',
    concurrency_value: 0,
    benefit_expires_at: 0,
    batch_no: '',
    campaign_name: '',
    channel: '',
    source_platform: '',
    external_order_no: '',
    notes: '',
  }
}

function makeApiResponse(id: number, quota: number): ApiResponse<Redemption> {
  return { success: true, data: makeRedemption(id, quota) }
}

describe('resolveRedemptionDetailResult', () => {
  test('rejects stale response after switching records', () => {
    expect(
      resolveRedemptionDetailResult({
        ignored: false,
        requestedId: 1,
        activeId: 2,
        result: makeApiResponse(1, 5),
      })
    ).toEqual({ apply: false, ok: false })
  })

  test('rejects ignored response', () => {
    expect(
      resolveRedemptionDetailResult({
        ignored: true,
        requestedId: 1,
        activeId: 1,
        result: makeApiResponse(1, 5),
      })
    ).toEqual({ apply: false, ok: false })
  })

  test('rejects mismatched response id', () => {
    expect(
      resolveRedemptionDetailResult({
        ignored: false,
        requestedId: 1,
        activeId: 1,
        result: makeApiResponse(2, 5),
      })
    ).toEqual({ apply: true, ok: false })
  })

  test('rejects failed or empty response', () => {
    expect(
      resolveRedemptionDetailResult({
        ignored: false,
        requestedId: 1,
        activeId: 1,
        result: { success: false, message: 'boom' },
      })
    ).toEqual({ apply: true, ok: false })
    expect(
      resolveRedemptionDetailResult({
        ignored: false,
        requestedId: 1,
        activeId: 1,
        result: undefined,
      })
    ).toEqual({ apply: true, ok: false })
  })

  test('accepts matching response', () => {
    expect(
      resolveRedemptionDetailResult({
        ignored: false,
        requestedId: 1,
        activeId: 1,
        result: makeApiResponse(1, 5),
      })
    ).toEqual({ apply: true, ok: true })
  })
})

describe('canSubmitRedemptionUpdate', () => {
  test('blocks update until detail is ready', () => {
    for (const status of ['idle', 'loading', 'error'] as const) {
      expect(
        canSubmitRedemptionUpdate({
          isUpdate: true,
          status,
          loadedId: 7,
          rowId: 7,
        })
      ).toBe(false)
    }
  })

  test('blocks update when loaded id differs from row id', () => {
    expect(
      canSubmitRedemptionUpdate({
        isUpdate: true,
        status: 'ready',
        loadedId: 1,
        rowId: 2,
      })
    ).toBe(false)
  })

  test('allows ready update with matching id and create mode', () => {
    expect(
      canSubmitRedemptionUpdate({
        isUpdate: true,
        status: 'ready',
        loadedId: 7,
        rowId: 7,
      })
    ).toBe(true)
    expect(
      canSubmitRedemptionUpdate({
        isUpdate: false,
        status: 'idle',
        loadedId: undefined,
        rowId: undefined,
      })
    ).toBe(true)
  })
})

describe('redemptionQuotaForSubmit', () => {
  test('preserves server quota when quota field is untouched', () => {
    expect(
      redemptionQuotaForSubmit({
        quotaDirty: false,
        baseQuota: 1750000,
        loadedQuota: 1750003,
        isUpdate: true,
        status: 'ready',
        loadedId: 7,
        rowId: 7,
      })
    ).toBe(1750003)
  })

  test('uses parsed quota when quota field is dirty', () => {
    expect(
      redemptionQuotaForSubmit({
        quotaDirty: true,
        baseQuota: 2000000,
        loadedQuota: 1750003,
        isUpdate: true,
        status: 'ready',
        loadedId: 7,
        rowId: 7,
      })
    ).toBe(2000000)
  })

  test('returns null when stale or not ready', () => {
    expect(
      redemptionQuotaForSubmit({
        quotaDirty: false,
        baseQuota: 100,
        loadedQuota: 999,
        isUpdate: true,
        status: 'ready',
        loadedId: 1,
        rowId: 2,
      })
    ).toBeNull()
    expect(
      redemptionQuotaForSubmit({
        quotaDirty: false,
        baseQuota: 100,
        loadedQuota: 999,
        isUpdate: true,
        status: 'loading',
        loadedId: undefined,
        rowId: 7,
      })
    ).toBeNull()
  })

  test('falls back to parsed quota when loaded quota is missing', () => {
    expect(
      redemptionQuotaForSubmit({
        quotaDirty: false,
        baseQuota: 100,
        loadedQuota: undefined,
        isUpdate: true,
        status: 'ready',
        loadedId: 7,
        rowId: 7,
      })
    ).toBe(100)
  })

  test('returns parsed quota in create mode', () => {
    expect(
      redemptionQuotaForSubmit({
        quotaDirty: false,
        baseQuota: 3000000,
        loadedQuota: undefined,
        isUpdate: false,
        status: 'idle',
        loadedId: undefined,
        rowId: undefined,
      })
    ).toBe(3000000)
  })
})


describe('redemption metadata form roundtrip', () => {
  test('preserves the six operational metadata fields', () => {
    const redemption: Redemption = {
      ...makeRedemption(9, 100),
      batch_no: 'BATCH-9',
      campaign_name: 'Campaign 9',
      channel: 'wechat',
      source_platform: 'taobao',
      external_order_no: 'ORDER-9',
      notes: 'metadata note',
    }
    const form = transformRedemptionToFormDefaults(redemption)
    expect(form.batch_no).toBe('BATCH-9')
    expect(form.campaign_name).toBe('Campaign 9')
    expect(form.channel).toBe('wechat')
    expect(form.source_platform).toBe('taobao')
    expect(form.external_order_no).toBe('ORDER-9')
    expect(form.notes).toBe('metadata note')
    const payload = transformFormDataToPayload(form)
    expect(payload.batch_no).toBe('BATCH-9')
    expect(payload.campaign_name).toBe('Campaign 9')
    expect(payload.channel).toBe('wechat')
    expect(payload.source_platform).toBe('taobao')
    expect(payload.external_order_no).toBe('ORDER-9')
    expect(payload.notes).toBe('metadata note')
  })
})
