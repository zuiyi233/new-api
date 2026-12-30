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
// LOCAL-ONLY: 时区展示工具。配置里存的是 IANA 名（Asia/Shanghai），运营看的是
// 「中国标准时间 UTC+8，现在 20:35」——这些函数负责把前者翻译成后者。

/** Common zones offered in the picker; any other IANA name can still be typed. */
export const COMMON_TIMEZONES = [
  'Asia/Shanghai',
  'Asia/Hong_Kong',
  'Asia/Taipei',
  'Asia/Tokyo',
  'Asia/Seoul',
  'Asia/Singapore',
  'Asia/Bangkok',
  'Asia/Kolkata',
  'Asia/Dubai',
  'UTC',
  'Europe/London',
  'Europe/Berlin',
  'Europe/Paris',
  'Europe/Moscow',
  'America/New_York',
  'America/Chicago',
  'America/Denver',
  'America/Los_Angeles',
  'America/Sao_Paulo',
  'Australia/Sydney',
  'Pacific/Auckland',
]

export function isValidTimezone(value: string): boolean {
  const timezone = value.trim()
  if (timezone === '') {
    return false
  }
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: timezone })
    return true
  } catch {
    return false
  }
}

/** Localized zone name, e.g. "China Standard Time" / "中国标准时间". */
export function timezoneName(value: string, locale?: string): string {
  const timezone = value.trim()
  if (timezone === '') {
    return ''
  }
  try {
    const parts = new Intl.DateTimeFormat(locale, {
      timeZone: timezone,
      timeZoneName: 'long',
    }).formatToParts(new Date())
    return parts.find((part) => part.type === 'timeZoneName')?.value ?? timezone
  } catch {
    return timezone
  }
}

/** Current UTC offset, e.g. "UTC+08:00". Empty when the zone is invalid. */
export function timezoneOffset(value: string, at: Date = new Date()): string {
  const timezone = value.trim()
  if (timezone === '') {
    return ''
  }
  try {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: timezone,
      timeZoneName: 'longOffset',
    }).formatToParts(at)
    const raw = parts.find((part) => part.type === 'timeZoneName')?.value ?? ''
    return raw === 'GMT' ? 'UTC' : raw.replace(/^GMT/, 'UTC')
  } catch {
    return ''
  }
}

/** Picker label: "中国标准时间 UTC+08:00". */
export function timezoneLabel(
  value: string,
  locale?: string,
  at: Date = new Date()
): string {
  const timezone = value.trim()
  if (!isValidTimezone(timezone)) {
    return timezone
  }
  const name = timezoneName(timezone, locale)
  const offset = timezoneOffset(timezone, at)
  return offset ? `${name} ${offset}` : name
}

/** Wall-clock time in the zone, e.g. "周四 20:35". */
export function formatTimeInTimezone(
  at: Date,
  value: string,
  locale?: string
): string {
  const timezone = value.trim()
  if (!isValidTimezone(timezone)) {
    return at.toLocaleString()
  }
  try {
    // Formatted in three parts on purpose: asking ICU for one combined string
    // produces cramped output in several locales (zh: "11/5周四21:47").
    const date = new Intl.DateTimeFormat(locale, {
      timeZone: timezone,
      month: 'short',
      day: 'numeric',
    }).format(at)
    const weekday = new Intl.DateTimeFormat(locale, {
      timeZone: timezone,
      weekday: 'short',
    }).format(at)
    const clock = new Intl.DateTimeFormat(locale, {
      timeZone: timezone,
      hour: '2-digit',
      minute: '2-digit',
      hourCycle: 'h23',
    }).format(at)
    return `${date} ${weekday} ${clock}`
  } catch {
    return at.toLocaleString()
  }
}
