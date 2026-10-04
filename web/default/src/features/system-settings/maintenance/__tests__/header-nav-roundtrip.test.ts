// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import {
  HEADER_NAV_DEFAULT,
  parseHeaderNavModules,
  serializeHeaderNavModules,
} from '../config'

// 覆盖 2026-09-12 修复的同构性契约：section 保存链路两侧使用同一
// toHeaderNavPayload/serialize 形状，parse（服务端读）与 serialize（提交写）
// 往返稳定，基线比对（serialized === initialSerialized）可靠。

describe('HeaderNavModules parse/serialize roundtrip', () => {
  it('roundtrips parse → serialize identically (baseline stable)', () => {
    const serialized = JSON.stringify(HEADER_NAV_DEFAULT)
    const parsed = parseHeaderNavModules(serialized)
    expect(serializeHeaderNavModules(parsed)).toBe(serialized)
  })

  it('preserves unknown extra fields on the stored config', () => {
    const stored = JSON.stringify({
      ...HEADER_NAV_DEFAULT,
      custom_module: true,
    })
    const parsed = parseHeaderNavModules(stored)
    expect((parsed as Record<string, unknown>)['custom_module']).toBe(true)
    expect(serializeHeaderNavModules(parsed)).toBe(stored)
  })

  it('treats absent module flags with defaults so first save diff is real', () => {
    // 服务端旧值为空对象（上游早期版本），parse 填默认值；
    // 用户不改任何开关时 payload 序列化与 parse 基线一致 → 提示无更改。
    const parsed = parseHeaderNavModules('{}')
    const reSerialized = serializeHeaderNavModules(parsed)
    expect(serializeHeaderNavModules(parseHeaderNavModules(reSerialized))).toBe(
      reSerialized
    )
  })
})
