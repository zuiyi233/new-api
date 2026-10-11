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
import i18next from 'i18next'

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object'
}

function messageText(value: unknown): string | undefined {
  if (
    typeof value !== 'string' ||
    !value.trim() ||
    value.trim() === 'success'
  ) {
    return undefined
  }
  // A proxy's HTML error document is not an actionable API error message.
  if (/^\s*(?:<!doctype|<html[\s>])/i.test(value)) return undefined
  return value
}

/**
 * The backend sends web console messages as English source text in
 * `message_key` (a key of the locale files) plus `message_params`, and keeps
 * the rendered English text in `message` for other API callers.
 */
export function getServerMessage(value: unknown): string | undefined {
  if (!isRecord(value)) return undefined
  if (typeof value.message_key === 'string' && value.message_key) {
    return i18next.t(
      value.message_key,
      isRecord(value.message_params) ? value.message_params : undefined
    )
  }
  return messageText(value.message)
}

/**
 * Translate text the backend stores or sends as an English source key without
 * params (task fail reasons, built-in group descriptions). The same fields also
 * carry upstream errors and administrator text; those have no locale entry and
 * are shown exactly as written, so interpolation and nesting stay off.
 */
export function translateServerText(
  t: (key: string, options?: Record<string, unknown>) => string,
  text: string
): string {
  return t(text, { skipInterpolation: true })
}
