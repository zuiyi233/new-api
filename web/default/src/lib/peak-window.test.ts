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
import { isPeakAt, summarizeWindows, windowAllowsAt } from './peak-window'

// The backend decides "is it peak" for routing and billing; this module only
// mirrors it to show the verdict. Every case below pins one rule from
// relaykit/dto.ChannelScheduleWindow.AllowsAt, so a drift shows up here first.
const SHANGHAI_BASE = { enabled: true, timezone: 'Asia/Shanghai', windows: [] }
function shanghai(iso: string): Date {
  return new Date(iso)
}

describe('windowAllowsAt', () => {
  const weekdayWindow = { days: [1], start: '09:00', end: '12:00' }

  it('includes the start minute and excludes the end minute', () => {
    expect(windowAllowsAt(weekdayWindow, 1, 9 * 60)).toBe(true)
    expect(windowAllowsAt(weekdayWindow, 1, 11 * 60 + 59)).toBe(true)
    expect(windowAllowsAt(weekdayWindow, 1, 12 * 60)).toBe(false)
    expect(windowAllowsAt(weekdayWindow, 1, 8 * 60 + 59)).toBe(false)
  })

  it('rejects a weekday the window does not list', () => {
    expect(windowAllowsAt(weekdayWindow, 2, 10 * 60)).toBe(false)
  })

  it('treats an empty day list as every day', () => {
    const window = { days: [], start: '09:00', end: '10:00' }
    for (const weekday of [0, 1, 2, 3, 4, 5, 6]) {
      expect(windowAllowsAt(window, weekday, 9 * 60 + 30)).toBe(true)
    }
  })

  it('gives an equal start and end the whole day', () => {
    const window = { days: [3], start: '00:00', end: '00:00' }
    expect(windowAllowsAt(window, 3, 0)).toBe(true)
    expect(windowAllowsAt(window, 3, 23 * 60 + 59)).toBe(true)
    expect(windowAllowsAt(window, 4, 12 * 60)).toBe(false)
  })

  it('attributes an overnight window to the day it started', () => {
    const window = { days: [1], start: '22:00', end: '02:00' }
    expect(windowAllowsAt(window, 1, 23 * 60)).toBe(true)
    expect(windowAllowsAt(window, 2, 60)).toBe(true)
    expect(windowAllowsAt(window, 2, 3 * 60)).toBe(false)
    expect(windowAllowsAt(window, 3, 60)).toBe(false)
  })

  it('ignores a window the backend cannot parse', () => {
    expect(windowAllowsAt({ days: [], start: '9', end: '18:00' }, 1, 0)).toBe(
      true
    )
  })
})

describe('isPeakAt', () => {
  const mondayMorning = {
    enabled: true,
    timezone: 'Asia/Shanghai',
    windows: [
      { days: [1, 2, 3, 4, 5], start: '09:00', end: '12:00' },
      { days: [1, 2, 3, 4, 5], start: '14:00', end: '18:00' },
    ],
  }

  it('reads the clock in the configured timezone, not the browser one', () => {
    // 01:30 UTC on Monday is 09:30 in Shanghai.
    expect(isPeakAt(mondayMorning, shanghai('2026-11-02T01:30:00Z'))).toBe(true)
    // 02:00 UTC Monday is 10:00 in Shanghai, still peak (inclusive start).
    expect(isPeakAt(mondayMorning, shanghai('2026-11-02T02:00:00Z'))).toBe(true)
    // 04:00 UTC is 12:00 Shanghai, end is exclusive.
    expect(isPeakAt(mondayMorning, shanghai('2026-11-02T04:00:00Z'))).toBe(
      false
    )
  })

  it('is never peak while disabled or without windows', () => {
    const at = shanghai('2026-11-02T02:00:00Z')
    expect(isPeakAt({ ...mondayMorning, enabled: false }, at)).toBe(false)
    expect(isPeakAt({ ...SHANGHAI_BASE, windows: [] }, at)).toBe(false)
  })
})

describe('summarizeWindows', () => {
  const translate = (key: string) => key

  it('collapses a consecutive weekday run into a range', () => {
    expect(
      summarizeWindows(
        [{ days: [1, 2, 3, 4, 5], start: '09:00', end: '12:00' }],
        translate
      )
    ).toBe('Mon–Fri 09:00-12:00')
  })

  it('names every day when no weekday is selected', () => {
    expect(
      summarizeWindows([{ days: [], start: '00:00', end: '23:59' }], translate)
    ).toBe('Every day 00:00-23:59')
  })

  it('joins separate windows', () => {
    expect(
      summarizeWindows(
        [
          { days: [1, 2, 3, 4, 5], start: '09:00', end: '12:00' },
          { days: [1, 2, 3, 4, 5], start: '14:00', end: '18:00' },
        ],
        translate
      )
    ).toBe('Mon–Fri 09:00-12:00 · Mon–Fri 14:00-18:00')
  })

  it('renders a weekend set in Monday-first order', () => {
    expect(
      summarizeWindows(
        [{ days: [6, 0], start: '10:00', end: '12:00' }],
        translate
      )
    ).toBe('Sat, Sun 10:00-12:00')
  })
})
