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
import { describe, expect, it } from 'vitest'
import { countPasswordCharacters } from './password-policy'
import {
  evaluatePasswordStrength,
  getPasswordConfirmationState,
} from './password-strength'

describe('evaluatePasswordStrength', () => {
  it('counts characters by Unicode code point', () => {
    expect(countPasswordCharacters('密码密码密码密')).toBe(7)
    expect(countPasswordCharacters('a😀b')).toBe(3)
  })

  it('reports empty and short passwords', () => {
    expect(evaluatePasswordStrength('').lengthState).toBe('empty')
    expect(evaluatePasswordStrength('a1!').lengthState).toBe('too-short')
    expect(evaluatePasswordStrength('a1!').meetsRequirements).toBe(false)
  })

  it('accepts the length policy regardless of variety', () => {
    const result = evaluatePasswordStrength('aaaaaaaa')
    expect(result.meetsRequirements).toBe(true)
    expect(result.guessable).toBe(true)
    expect(result.score).toBe(1)
  })

  it('rejects passwords longer than the maximum', () => {
    const result = evaluatePasswordStrength('a'.repeat(129))
    expect(result.lengthState).toBe('too-long')
    expect(result.meetsRequirements).toBe(false)
  })

  it('treats a whole common password with a suffix as guessable', () => {
    expect(evaluatePasswordStrength('Password123!').guessable).toBe(true)
    expect(
      evaluatePasswordStrength('administrator forest lake').guessable
    ).toBe(false)
  })

  it('detects repeated characters and straight runs only as whole passwords', () => {
    expect(evaluatePasswordStrength('11111111').guessable).toBe(true)
    expect(evaluatePasswordStrength('12345678').guessable).toBe(true)
    expect(evaluatePasswordStrength('qwertyui').guessable).toBe(true)
    expect(
      evaluatePasswordStrength('correct-horse-battery-staple').guessable
    ).toBe(false)
  })

  it('rates by length and character variety', () => {
    expect(evaluatePasswordStrength('abcdefgh').score).toBe(1)
    expect(evaluatePasswordStrength('abcdefg1').score).toBe(2)
    expect(evaluatePasswordStrength('Abcdefghijk1').score).toBe(3)
    expect(evaluatePasswordStrength('correct horse battery staple').score).toBe(
      4
    )
  })

  it('lists every rule with its evaluated state', () => {
    const result = evaluatePasswordStrength('Abcdefghijklm1!')
    expect(result.rules.map((rule) => rule.id)).toEqual([
      'length',
      'long',
      'case',
      'digit',
      'symbol',
    ])
    expect(result.rules.every((rule) => rule.met)).toBe(true)
  })
})

describe('getPasswordConfirmationState', () => {
  it('reports empty, match and mismatch', () => {
    expect(getPasswordConfirmationState('abc', '')).toBe('empty')
    expect(getPasswordConfirmationState('abc', 'abc')).toBe('match')
    expect(getPasswordConfirmationState('abc', 'abd')).toBe('mismatch')
  })
})
