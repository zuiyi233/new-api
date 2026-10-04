import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { shouldTriggerTurnstileChallenge } from './turnstile.ts'

describe('shouldTriggerTurnstileChallenge', () => {
  test('returns false when turnstile is disabled', () => {
    assert.equal(
      shouldTriggerTurnstileChallenge(false, 'Turnstile token 为空'),
      false
    )
  })

  test('returns true for missing message when turnstile is enabled', () => {
    assert.equal(shouldTriggerTurnstileChallenge(true, undefined), true)
  })

  test('returns true for turnstile-related messages when enabled', () => {
    assert.equal(
      shouldTriggerTurnstileChallenge(true, 'Turnstile token 为空'),
      true
    )
    assert.equal(
      shouldTriggerTurnstileChallenge(true, 'Turnstile 校验失败，请刷新重试！'),
      true
    )
  })

  test('returns false for unrelated messages when enabled', () => {
    assert.equal(shouldTriggerTurnstileChallenge(true, '余额不足'), false)
  })
})
