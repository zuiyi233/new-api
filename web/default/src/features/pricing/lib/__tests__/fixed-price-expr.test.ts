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
import type { PricingModel } from '../../types'
import { parseTiersFromExpr } from '../billing-expr'
import {
  getDynamicRequestPrice,
  hasAnyPositivePrice,
  hasPositiveFixedPrice,
  shouldShowFixedPrice,
} from '../dynamic-price'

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

// LOCAL-ADAPT: upstream 5a59d6915 — 按次价维度「全 0 时在另有价格下隐藏」语义。
describe('zero per-request fixed price display', () => {
  test('a fixed price zero in every tier is hidden while another price is set', () => {
    const tiers = parseTiersFromExpr(
      'len <= 32000 ? tier("short", fixed(0)) : tier("long", p * 2 + c * 8)'
    )
    expect(tiers).toHaveLength(2)
    expect(hasPositiveFixedPrice(tiers)).toBe(false)
    expect(hasAnyPositivePrice(tiers)).toBe(true)
    expect(shouldShowFixedPrice(tiers, tiers[0])).toBe(false)
    expect(shouldShowFixedPrice(tiers, tiers[1])).toBe(false)
  })

  test('a zero fixed price stays when another tier sets the same dimension', () => {
    const tiers = parseTiersFromExpr(
      'len <= 32000 ? tier("short", fixed(0.01)) : tier("long", fixed(0))'
    )
    expect(hasPositiveFixedPrice(tiers)).toBe(true)
    expect(shouldShowFixedPrice(tiers, tiers[0])).toBe(true)
    expect(shouldShowFixedPrice(tiers, tiers[1])).toBe(true)
  })

  test('a model priced at zero throughout keeps its zero fixed price', () => {
    const tiers = parseTiersFromExpr('tier("free", fixed(0))')
    expect(hasAnyPositivePrice(tiers)).toBe(false)
    expect(shouldShowFixedPrice(tiers, tiers[0])).toBe(true)
  })

  test('token-priced tiers without a fixed price are never shown as per-request', () => {
    const tiers = parseTiersFromExpr('tier("base", p * 0.7)')
    expect(hasAnyPositivePrice(tiers)).toBe(true)
    expect(shouldShowFixedPrice(tiers, tiers[0])).toBe(false)
  })

  test('per-request sorting reads the base fixed price from a dynamic model', () => {
    const model = (billingExpr: string): PricingModel => ({
      id: 1,
      model_name: 'm',
      quota_type: 0,
      model_ratio: 1,
      completion_ratio: 1,
      enable_groups: ['default'],
      billing_mode: 'tiered_expr',
      billing_expr: billingExpr,
    })
    expect(getDynamicRequestPrice(model('tier("request", fixed(0.02))'))).toBe(
      0.02
    )
    expect(getDynamicRequestPrice(model('tier("base", p * 1)'))).toBeUndefined()
    expect(getDynamicRequestPrice(model('tier("free", fixed(0))'))).toBe(0)
  })
})
