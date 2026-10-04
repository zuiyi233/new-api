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
/**
 * Application-wide constants
 */

// System Configuration Defaults
const getBootstrapStatus = (): {
  system_name?: string
  logo?: string
} | null => {
  try {
    if (typeof window === 'undefined') return null
    const raw = window.localStorage.getItem('status')
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return null
    return parsed as { system_name?: string; logo?: string }
  } catch {
    return null
  }
}

const bootstrapStatus = getBootstrapStatus()
const bootstrapSystemName =
  typeof bootstrapStatus?.system_name === 'string'
    ? bootstrapStatus.system_name.trim()
    : ''
const bootstrapLogo =
  typeof bootstrapStatus?.logo === 'string' ? bootstrapStatus.logo.trim() : ''

export const DEFAULT_SYSTEM_NAME = bootstrapSystemName || '喵呜AI'
export const DEFAULT_LOGO = bootstrapLogo || '/logo.png'

// LocalStorage Keys
export const STORAGE_KEYS = {
  SYSTEM_NAME: 'system_name',
  LOGO: 'logo',
  FOOTER_HTML: 'footer_html',
} as const
