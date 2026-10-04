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
import { formatCurrencyFromUSD, formatQuotaWithCurrency } from './currency'
import {
  formatCompactNumber,
  formatNumber,
  formatPercent,
  formatQuota,
} from './format'

// NOTE: formatQuota / formatQuotaWithCurrency / formatCurrencyFromUSD resolve
// the ICU locale internally (no locale argument), so the golden strings below
// follow the ambient zh-CN locale of the dev/CI machine (decimal point ".", no
// group separator surprises for these magnitudes). formatNumber family tests
// pin the locale explicitly via the `locales` argument.

describe('formatQuota', () => {
  it('formats normal finite quota values unchanged', () => {
    expect(formatQuota(0)).toBe('$0')
    expect(formatQuota(500000)).toBe('$1')
    expect(formatQuota(1000)).toBe('$0.002')
  })

  it('renders non-finite quota as "-" instead of garbage or a crash', () => {
    expect(formatQuota(Number.NaN)).toBe('-')
    expect(formatQuota(Number.POSITIVE_INFINITY)).toBe('-')
    expect(formatQuota(Number.NEGATIVE_INFINITY)).toBe('-')
  })

  it('keeps huge safe-integer quota readable without NaN/Infinity', () => {
    expect(formatQuota(Number.MAX_SAFE_INTEGER)).toBe('$18,014,398,509.48')
    expect(formatQuota(Number.MIN_SAFE_INTEGER)).toBe('-$18,014,398,509.48')
    expect(formatQuota(1234567890123456)).toBe('$2,469,135,780.25')
  })
})

describe('formatQuotaWithCurrency', () => {
  it('formats normal quota values', () => {
    expect(formatQuotaWithCurrency(5000000)).toBe('$10')
    expect(formatQuotaWithCurrency(0)).toBe('$0')
  })

  it('renders non-finite quota as "-"', () => {
    expect(formatQuotaWithCurrency(Number.NaN)).toBe('-')
    expect(formatQuotaWithCurrency(Number.POSITIVE_INFINITY)).toBe('-')
    expect(formatQuotaWithCurrency(Number.NEGATIVE_INFINITY)).toBe('-')
  })

  it('keeps huge safe-integer quota readable', () => {
    expect(formatQuotaWithCurrency(Number.MAX_SAFE_INTEGER)).toBe(
      '$18,014,398,509.48'
    )
  })
})

describe('formatCurrencyFromUSD', () => {
  it('formats normal USD amounts', () => {
    expect(formatCurrencyFromUSD(0)).toBe('$0')
    expect(formatCurrencyFromUSD(1.5)).toBe('$1.5')
    expect(formatCurrencyFromUSD(0.002)).toBe('$0.002')
  })

  it('renders non-finite amounts as "-"', () => {
    expect(formatCurrencyFromUSD(Number.NaN)).toBe('-')
    expect(formatCurrencyFromUSD(Number.POSITIVE_INFINITY)).toBe('-')
    expect(formatCurrencyFromUSD(Number.NEGATIVE_INFINITY)).toBe('-')
    expect(formatCurrencyFromUSD(null)).toBe('-')
    expect(formatCurrencyFromUSD(undefined)).toBe('-')
  })

  it('keeps huge safe-integer amounts readable without NaN/Infinity', () => {
    expect(formatCurrencyFromUSD(Number.MAX_SAFE_INTEGER)).toBe(
      '$9,007,199,254,740,991'
    )
    expect(formatCurrencyFromUSD(Number.MIN_SAFE_INTEGER)).toBe(
      '-$9,007,199,254,740,991'
    )
    expect(formatCurrencyFromUSD(1234567890123456)).toBe('$1,234,567,890,123,456')
  })
})

describe('formatNumber family non-finite guard', () => {
  it('formatNumber keeps normal values and collapses non-finite input', () => {
    expect(formatNumber(1234.567, 'en-US')).toBe('1,234.57')
    expect(formatNumber(0, 'en-US')).toBe('0')
    expect(formatNumber(Number.NaN, 'en-US')).toBe('-')
    expect(formatNumber(Number.POSITIVE_INFINITY, 'en-US')).toBe('-')
    expect(formatNumber(Number.NEGATIVE_INFINITY, 'en-US')).toBe('-')
    expect(formatNumber(null, 'en-US')).toBe('-')
  })

  it('formatCompactNumber keeps normal values and collapses non-finite input', () => {
    expect(formatCompactNumber(12345, 'en-US')).toBe('12.3K')
    expect(formatCompactNumber(0, 'en-US')).toBe('0')
    expect(formatCompactNumber(Number.POSITIVE_INFINITY, 'en-US')).toBe('-')
    expect(formatCompactNumber(Number.NEGATIVE_INFINITY, 'en-US')).toBe('-')
  })

  it('formatPercent keeps normal values and collapses non-finite input', () => {
    expect(formatPercent(25)).toBe('25%')
    expect(formatPercent(0)).toBe('0%')
    expect(formatPercent(Number.NaN)).toBe('-')
    expect(formatPercent(Number.POSITIVE_INFINITY)).toBe('-')
    expect(formatPercent(Number.NEGATIVE_INFINITY)).toBe('-')
  })
})
