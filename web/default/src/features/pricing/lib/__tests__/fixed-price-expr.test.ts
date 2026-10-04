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
// LOCAL-ADAPT: upstream 064ed943e — tier(name, fixed(amount)) 解析回归。
import { describe, expect, test } from 'vitest'
import { parseTiersFromExpr } from '../billing-expr'

describe('parseTiersFromExpr fixed pricing', () => {
  test('flat fixed leaf exposes billing unit and price', () => {
    const tiers = parseTiersFromExpr('tier("request", fixed(0.01))')
    expect(tiers).toHaveLength(1)
    expect(tiers[0].label).toBe('request')
    expect(tiers[0].billingUnit).toBe('request')
    expect(tiers[0].fixedPrice).toBe(0.01)
  })

  test('explicit fixed(0) stays free and request-priced', () => {
    const tiers = parseTiersFromExpr('tier("free", fixed(0))')
    expect(tiers).toHaveLength(1)
    expect(tiers[0].billingUnit).toBe('request')
    expect(tiers[0].fixedPrice).toBe(0)
  })

  test('mixed conditional keeps token fallback as token-priced', () => {
    const tiers = parseTiersFromExpr(
      'len <= 32000 ? tier("short", fixed(0.01)) : tier("long", p * 2 + c * 8)'
    )
    expect(tiers).toHaveLength(2)
    expect(tiers[0].billingUnit).toBe('request')
    expect(tiers[0].fixedPrice).toBe(0.01)
    expect(tiers[1].billingUnit).toBeUndefined()
    expect(tiers[1].fixedPrice).toBeUndefined()
  })

  test('plain token expression has no billing unit', () => {
    const tiers = parseTiersFromExpr('tier("base", p * 2.5 + c * 15)')
    expect(tiers).toHaveLength(1)
    expect(tiers[0].billingUnit).toBeUndefined()
  })
})
