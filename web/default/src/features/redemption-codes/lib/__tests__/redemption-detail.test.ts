/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or (at your
option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.
*/
import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import type { Redemption } from '../../types'
import {
  canSubmitRedemptionUpdate,
  redemptionQuotaForSubmit,
  resolveRedemptionDetailResult,
} from '../redemption-detail.ts'

function makeApiResponse(id: number, quota: number) {
  return {
    success: true,
    data: { id, quota, name: 'r' } as Redemption,
  }
}

describe('resolveRedemptionDetailResult — stale response guard', () => {
  test('A -> B 切换：A 的迟到响应被拒绝，不污染 B', () => {
    // 用户先打开 A（请求目标 = A），随后切到 B（当前激活 = B）。
    const outcome = resolveRedemptionDetailResult({
      ignored: false,
      requestedId: 1,
      activeId: 2,
      result: makeApiResponse(1, 5),
    })
    assert.deepEqual(outcome, { apply: false, ok: false })
  })

  test('请求已被 cleanup 作废的迟到响应不应用', () => {
    const outcome = resolveRedemptionDetailResult({
      ignored: true,
      requestedId: 1,
      activeId: 1,
      result: makeApiResponse(1, 5),
    })
    assert.deepEqual(outcome, { apply: false, ok: false })
  })

  test('响应 ID 与请求 ID 不一致 → 按加载失败处理，不进表单', () => {
    const outcome = resolveRedemptionDetailResult({
      ignored: false,
      requestedId: 1,
      activeId: 1,
      result: makeApiResponse(2, 5),
    })
    assert.deepEqual(outcome, { apply: true, ok: false })
  })

  test('请求失败或空数据 → 加载失败', () => {
    const failed = resolveRedemptionDetailResult({
      ignored: false,
      requestedId: 1,
      activeId: 1,
      result: { success: false, message: 'boom' },
    })
    assert.deepEqual(failed, { apply: true, ok: false })

    const empty = resolveRedemptionDetailResult({
      ignored: false,
      requestedId: 1,
      activeId: 1,
      result: undefined,
    })
    assert.deepEqual(empty, { apply: true, ok: false })
  })

  test('正常匹配 → 应用成功', () => {
    const outcome = resolveRedemptionDetailResult({
      ignored: false,
      requestedId: 1,
      activeId: 1,
      result: makeApiResponse(1, 5),
    })
    assert.deepEqual(outcome, { apply: true, ok: true })
  })
})

describe('canSubmitRedemptionUpdate — update gate', () => {
  test('更新模式：未 ready（loading/error/idle）禁止提交', () => {
    for (const status of ['idle', 'loading', 'error'] as const) {
      assert.equal(
        canSubmitRedemptionUpdate({
          isUpdate: true,
          status,
          loadedId: 7,
          rowId: 7,
        }),
        false,
        `status=${status} 必须禁止提交`
      )
    }
  })

  test('更新模式：已 ready 但 ID 不匹配禁止提交', () => {
    assert.equal(
      canSubmitRedemptionUpdate({
        isUpdate: true,
        status: 'ready',
        loadedId: 1,
        rowId: 2,
      }),
      false
    )
  })

  test('更新模式：已 ready 且 ID 匹配允许提交', () => {
    assert.equal(
      canSubmitRedemptionUpdate({
        isUpdate: true,
        status: 'ready',
        loadedId: 7,
        rowId: 7,
      }),
      true
    )
  })

  test('创建模式始终允许', () => {
    assert.equal(
      canSubmitRedemptionUpdate({
        isUpdate: false,
        status: 'idle',
        loadedId: undefined,
        rowId: undefined,
      }),
      true
    )
  })
})

describe('redemptionQuotaForSubmit — quota decision', () => {
  test('只改名称（quota 未 dirty）保留服务端原值，无小数往返', () => {
    // 服务端显式额度是非整洁值（可能带小数精度损失），改名保存时必须原样保留。
    const serverQuota = 1750003
    const quota = redemptionQuotaForSubmit({
      quotaDirty: false,
      baseQuota: 1750000,
      loadedQuota: serverQuota,
      isUpdate: true,
      status: 'ready',
      loadedId: 7,
      rowId: 7,
    })
    assert.equal(quota, serverQuota)
  })

  test('修改 quota 才重算：dirty 时使用重新解析的额度', () => {
    const quota = redemptionQuotaForSubmit({
      quotaDirty: true,
      baseQuota: 2000000,
      loadedQuota: 1750003,
      isUpdate: true,
      status: 'ready',
      loadedId: 7,
      rowId: 7,
    })
    assert.equal(quota, 2000000)
  })

  test('A -> B 乱序到达时禁止提交（quota 决策返回 null）', () => {
    // A 的响应先到达，但当前激活的是 B：即便状态为 ready 也不会误用 A 的额度。
    const quota = redemptionQuotaForSubmit({
      quotaDirty: false,
      baseQuota: 100,
      loadedQuota: 999,
      isUpdate: true,
      status: 'ready',
      loadedId: 1,
      rowId: 2,
    })
    assert.equal(quota, null)
  })

  test('更新模式未 ready → null（禁止提交）', () => {
    const quota = redemptionQuotaForSubmit({
      quotaDirty: false,
      baseQuota: 100,
      loadedQuota: 999,
      isUpdate: true,
      status: 'loading',
      loadedId: undefined,
      rowId: 7,
    })
    assert.equal(quota, null)
  })

  test('loadedQuota 缺失但已 ready 时回退解析值（防御）', () => {
    const quota = redemptionQuotaForSubmit({
      quotaDirty: false,
      baseQuota: 100,
      loadedQuota: undefined,
      isUpdate: true,
      status: 'ready',
      loadedId: 7,
      rowId: 7,
    })
    assert.equal(quota, 100)
  })

  test('创建模式返回解析后的额度', () => {
    const quota = redemptionQuotaForSubmit({
      quotaDirty: false,
      baseQuota: 3000000,
      loadedQuota: undefined,
      isUpdate: false,
      status: 'idle',
      loadedId: undefined,
      rowId: undefined,
    })
    assert.equal(quota, 3000000)
  })
})
