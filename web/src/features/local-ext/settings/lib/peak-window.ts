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
// LOCAL-ONLY: 峰谷窗口判定。与后端 relaykit/dto.ChannelScheduleWindow.AllowsAt
// 逐条对齐 —— 路由跳过与计费 peak() 都按后端那一份判定，前端只负责把结果说清楚，
// 因此边界（含端点/跨午夜归属）必须与后端完全一致，改动时两侧同改。

export type PeakWindow = {
  /** 0 = 周日 … 6 = 周六；空数组表示每天。 */
  days: number[]
  /** "HH:MM" */
  start: string
  /** "HH:MM" */
  end: string
}

export type PeakSetting = {
  enabled: boolean
  timezone: string
  windows: PeakWindow[]
}

const WEEKDAY_LABELS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']

const WEEKDAY_INDEX: Record<string, number> = {
  Sun: 0,
  Mon: 1,
  Tue: 2,
  Wed: 3,
  Thu: 4,
  Fri: 5,
  Sat: 6,
}

type Translate = (key: string, options?: Record<string, unknown>) => string

export function parseClockMinutes(value: string): number | null {
  const match = /^(\d{1,2}):(\d{2})$/.exec(value.trim())
  if (!match) {
    return null
  }
  const hours = Number(match[1])
  const minutes = Number(match[2])
  if (hours > 23 || minutes > 59) {
    return null
  }
  return hours * 60 + minutes
}

function weekdayInZone(at: Date, timezone: string): number {
  try {
    const label = new Intl.DateTimeFormat('en-US', {
      timeZone: timezone,
      weekday: 'short',
    }).format(at)
    return WEEKDAY_INDEX[label] ?? at.getDay()
  } catch {
    return at.getDay()
  }
}

function minutesInZone(at: Date, timezone: string): number {
  try {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: timezone,
      hour: '2-digit',
      minute: '2-digit',
      hourCycle: 'h23',
    }).formatToParts(at)
    const hours = Number(parts.find((part) => part.type === 'hour')?.value ?? 0)
    const minutes = Number(
      parts.find((part) => part.type === 'minute')?.value ?? 0
    )
    return (hours % 24) * 60 + minutes
  } catch {
    return at.getHours() * 60 + at.getMinutes()
  }
}

function dayAllowed(days: number[], weekday: number): boolean {
  if (days.length === 0) {
    return true
  }
  return days.includes(weekday)
}

/**
 * Mirrors the backend window semantics: start is inclusive, end is exclusive, an
 * equal start/end covers the whole day, and an overnight window belongs to the
 * weekday it started on. A window that cannot be parsed is ignored by the
 * backend, so it must never exclude anything here either.
 */
export function windowAllowsAt(
  window: PeakWindow,
  weekday: number,
  minutes: number
): boolean {
  const start = parseClockMinutes(window.start)
  const end = parseClockMinutes(window.end)
  if (start === null || end === null) {
    return true
  }
  if (start === end) {
    return dayAllowed(window.days, weekday)
  }
  if (start < end) {
    return dayAllowed(window.days, weekday) && minutes >= start && minutes < end
  }
  if (minutes >= start) {
    return dayAllowed(window.days, weekday)
  }
  if (minutes < end) {
    return dayAllowed(window.days, (weekday + 6) % 7)
  }
  return false
}

/** A disabled setting or one without windows is never peak. */
export function isPeakAt(setting: PeakSetting, at: Date = new Date()): boolean {
  if (!setting.enabled || setting.windows.length === 0) {
    return false
  }
  const timezone = setting.timezone.trim()
  const weekday = weekdayInZone(at, timezone)
  const minutes = minutesInZone(at, timezone)
  return setting.windows.some((window) =>
    windowAllowsAt(window, weekday, minutes)
  )
}

function dayLabel(days: number[], translate: Translate): string {
  // Read the week as Monday..Sunday so a weekend set renders "Sat, Sun" rather
  // than "Sun, Sat"; the stored values keep Go's Sunday=0 indexing.
  const weekOrder = (day: number) => (day === 0 ? 7 : day)
  const sorted = [...new Set(days)].sort(
    (a, b) => weekOrder(a) - weekOrder(b)
  )
  if (sorted.length === 0 || sorted.length === 7) {
    return translate('Every day')
  }
  const consecutive = sorted.every(
    (day, index) =>
      index === 0 || weekOrder(day) === weekOrder(sorted[index - 1]) + 1
  )
  if (consecutive && sorted.length >= 3) {
    const first = sorted[0]
    const last = sorted.at(-1) ?? first
    return `${translate(WEEKDAY_LABELS[first])}–${translate(WEEKDAY_LABELS[last])}`
  }
  return sorted.map((day) => translate(WEEKDAY_LABELS[day])).join(', ')
}

/** Human summary such as "Mon–Fri 09:00-12:00 · Mon–Fri 14:00-18:00". */
export function summarizeWindows(
  windows: PeakWindow[],
  translate: Translate
): string {
  return windows
    .map(
      (window) =>
        `${dayLabel(window.days, translate)} ${window.start}-${window.end}`
    )
    .join(' · ')
}
