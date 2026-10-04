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
import { toFiniteQuota } from '../components/user-quota-cell'

describe('toFiniteQuota display guard (9a2d660 overflow protection)', () => {
  test('passes finite values through unchanged', () => {
    expect(toFiniteQuota(0)).toBe(0)
    expect(toFiniteQuota(42)).toBe(42)
    expect(toFiniteQuota(-7)).toBe(-7)
    expect(toFiniteQuota(Number.MAX_SAFE_INTEGER)).toBe(Number.MAX_SAFE_INTEGER)
  })

  test('collapses NaN and infinities to zero so progress math stays finite', () => {
    expect(toFiniteQuota(Number.NaN)).toBe(0)
    expect(toFiniteQuota(Number.POSITIVE_INFINITY)).toBe(0)
    expect(toFiniteQuota(Number.NEGATIVE_INFINITY)).toBe(0)
  })

  test('saturating total keeps the cell renderable for huge stored quota', () => {
    const used = toFiniteQuota(Number.MAX_SAFE_INTEGER - 1)
    const remaining = toFiniteQuota(Number.MAX_SAFE_INTEGER)
    const total = Math.min(used + remaining, Number.MAX_SAFE_INTEGER)
    expect(total).toBe(Number.MAX_SAFE_INTEGER)
    expect(total).toBeGreaterThan(0)
  })

  test('zero total short-circuits the percentage path instead of NaN', () => {
    const used = toFiniteQuota(Number.NaN)
    const remaining = toFiniteQuota(Number.NaN)
    const total = Math.min(used + remaining, Number.MAX_SAFE_INTEGER)
    expect(total).toBe(0)
    const percentage = total > 0 ? (remaining / total) * 100 : 0
    expect(percentage).toBe(0)
    expect(Number.isFinite(percentage)).toBe(true)
  })
})
