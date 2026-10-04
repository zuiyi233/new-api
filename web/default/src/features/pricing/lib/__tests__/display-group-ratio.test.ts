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
import { getDynamicDisplayGroupRatio } from '../dynamic-price'
import { getConfiguredGroupRatio } from '../model-helpers'
import type { PricingModel } from '../../types'

function makeModel(overrides: Partial<PricingModel>): PricingModel {
  return {
    model_name: 'gpt-4o',
    quota_type: 'token',
    model_price: 1,
    model_ratio: 1,
    completion_ratio: 1,
    cache_ratio: 1,
    create_cache_ratio: 1,
    image_ratio: 1,
    audio_ratio: 1,
    audio_completion_ratio: 1,
    group_ratio: { default: 1, premium: 0.5, vip: 0.8 },
    enable_groups: ['default', 'premium', 'vip'],
    billing_mode: 'tiered_expr',
    billing_expr: '',
    ...overrides,
  } as PricingModel
}

describe('dynamic pricing group selection (97bbb7c)', () => {
  test('selected group ratio wins when it is enabled for the model', () => {
    const model = makeModel({})
    expect(getDynamicDisplayGroupRatio(model, 'premium')).toBe(0.5)
    expect(getDynamicDisplayGroupRatio(model, 'vip')).toBe(0.8)
  })

  test('no selection shows the cheapest enabled group ratio', () => {
    const model = makeModel({})
    expect(getDynamicDisplayGroupRatio(model)).toBe(0.5)
    expect(getDynamicDisplayGroupRatio(model, 'all')).toBe(0.5)
  })

  test('selection of a group outside enable_groups falls back to best price', () => {
    const model = makeModel({})
    expect(getDynamicDisplayGroupRatio(model, 'ghost')).toBe(0.5)
  })

  test('zero ratios are preserved instead of collapsing to default', () => {
    const model = makeModel({ group_ratio: { default: 0, premium: 0.5 } })
    expect(getConfiguredGroupRatio(model.group_ratio ?? {}, 'default')).toBe(0)
    expect(getDynamicDisplayGroupRatio(model, 'default')).toBe(0)
    // best-price path still respects a real zero
    expect(getDynamicDisplayGroupRatio(model)).toBe(0)
  })

  test('empty enable groups resolve to a neutral ratio of 1', () => {
    const model = makeModel({ enable_groups: [] })
    expect(getDynamicDisplayGroupRatio(model, 'premium')).toBe(1)
    expect(getDynamicDisplayGroupRatio(model)).toBe(1)
  })
})
