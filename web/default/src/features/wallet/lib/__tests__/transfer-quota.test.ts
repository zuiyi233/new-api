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
import {
  parseQuotaFromDollars,
  quotaUnitsToDollars,
} from '@/lib/format'
import type { CurrencyConfig } from '@/stores/system-config-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

function setCurrency(config: Partial<CurrencyConfig>) {
  useSystemConfigStore.setState({
    config: {
      ...useSystemConfigStore.getState().config,
      currency: {
        ...useSystemConfigStore.getState().config.currency,
        ...config,
      },
    },
  })
}

describe('transfer quota unit conversion (90fa6fe)', () => {
  test('default USD config: $1 equals 500,000 quota units both ways', () => {
    setCurrency({
      displayInCurrency: true,
      quotaDisplayType: 'USD',
      quotaPerUnit: 500000,
      usdExchangeRate: 1,
      customCurrencySymbol: '¤',
      customCurrencyExchangeRate: 1,
    })

    expect(quotaUnitsToDollars(500000)).toBe(1)
    expect(quotaUnitsToDollars(1000000)).toBe(2)
    expect(parseQuotaFromDollars(1)).toBe(500000)
    expect(parseQuotaFromDollars(0.5)).toBe(250000)
  })

  test('custom quota per unit shifts the conversion boundary', () => {
    setCurrency({
      displayInCurrency: true,
      quotaDisplayType: 'USD',
      quotaPerUnit: 1000000,
      usdExchangeRate: 1,
      customCurrencySymbol: '¤',
      customCurrencyExchangeRate: 1,
    })

    expect(quotaUnitsToDollars(1000000)).toBe(1)
    expect(parseQuotaFromDollars(1)).toBe(1000000)
    expect(parseQuotaFromDollars(2)).toBe(2000000)
  })

  test('exchange rate converts displayed amount back to USD first', () => {
    setCurrency({
      displayInCurrency: true,
      quotaDisplayType: 'CNY',
      quotaPerUnit: 500000,
      usdExchangeRate: 7,
      customCurrencySymbol: '¤',
      customCurrencyExchangeRate: 1,
    })

    expect(quotaUnitsToDollars(500000)).toBe(7)
    expect(parseQuotaFromDollars(7)).toBe(500000)
    expect(parseQuotaFromDollars(14)).toBe(1000000)
  })

  test('tokens-only display mode passes units through unchanged', () => {
    setCurrency({
      displayInCurrency: true,
      quotaDisplayType: 'TOKENS',
      quotaPerUnit: 500000,
      usdExchangeRate: 1,
      customCurrencySymbol: '¤',
      customCurrencyExchangeRate: 1,
    })

    expect(quotaUnitsToDollars(500000)).toBe(500000)
    expect(parseQuotaFromDollars(500000)).toBe(500000)
  })

  test('non-finite input cannot produce a transferable quota', () => {
    setCurrency({
      displayInCurrency: true,
      quotaDisplayType: 'USD',
      quotaPerUnit: 500000,
      usdExchangeRate: 1,
      customCurrencySymbol: '¤',
      customCurrencyExchangeRate: 1,
    })

    expect(parseQuotaFromDollars(Number.NaN)).toBe(0)
    expect(parseQuotaFromDollars(Number.POSITIVE_INFINITY)).toBe(0)
    expect(Number.isFinite(quotaUnitsToDollars(Number.NaN))).toBe(false)
  })
})
