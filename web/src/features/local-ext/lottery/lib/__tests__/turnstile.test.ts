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

import { shouldTriggerTurnstileChallenge } from '../turnstile'

describe('shouldTriggerTurnstileChallenge', () => {
  test('returns false when turnstile is disabled', () => {
    expect(shouldTriggerTurnstileChallenge(false, 'Turnstile token 为空')).toBe(
      false
    )
  })

  test('returns true for missing message when turnstile is enabled', () => {
    expect(shouldTriggerTurnstileChallenge(true, undefined)).toBe(true)
  })

  test('returns true for turnstile-related messages when enabled', () => {
    expect(shouldTriggerTurnstileChallenge(true, 'Turnstile token 为空')).toBe(
      true
    )
    expect(
      shouldTriggerTurnstileChallenge(true, 'Turnstile 校验失败，请刷新重试！')
    ).toBe(true)
  })

  test('returns false for unrelated messages when enabled', () => {
    expect(shouldTriggerTurnstileChallenge(true, '余额不足')).toBe(false)
  })
})
