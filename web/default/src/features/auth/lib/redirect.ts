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

const SERVER_HANDLED_AUTH_REDIRECT_PREFIXES = ['/oauth/authorize'] as const
const BLOCKED_AUTH_REDIRECT_PREFIXES = [
  '/api',
  '/assets',
  '/static',
  '/oauth',
] as const
const BLOCKED_AUTH_REDIRECT_PATHS = [
  '/login',
  '/register',
  '/sign-in',
  '/sign-up',
  '/otp',
] as const

function getAuthRedirectBaseOrigin() {
  return typeof window !== 'undefined'
    ? window.location.origin
    : 'http://new-api.local'
}

function hasPathPrefix(pathname: string, prefix: string) {
  return pathname === prefix || pathname.startsWith(`${prefix}/`)
}

function isServerHandledAuthRedirectPath(pathname: string) {
  return SERVER_HANDLED_AUTH_REDIRECT_PREFIXES.some((prefix) =>
    hasPathPrefix(pathname, prefix)
  )
}

function isSafeAppRedirectPath(pathname: string) {
  if (isServerHandledAuthRedirectPath(pathname)) {
    return true
  }
  if (BLOCKED_AUTH_REDIRECT_PATHS.some((path) => pathname === path)) {
    return false
  }
  return !BLOCKED_AUTH_REDIRECT_PREFIXES.some((prefix) =>
    hasPathPrefix(pathname, prefix)
  )
}

export function getSafeAuthRedirect(redirect?: string): string | undefined {
  if (!redirect) return undefined

  const trimmed = redirect.trim()
  if (/^[a-z][a-z0-9+.-]*:/i.test(trimmed)) {
    const baseOrigin = getAuthRedirectBaseOrigin()
    try {
      const parsed = new URL(trimmed)
      if (parsed.origin !== baseOrigin) return undefined
      if (!isSafeAppRedirectPath(parsed.pathname)) return undefined
      return `${parsed.pathname}${parsed.search}${parsed.hash}`
    } catch {
      return undefined
    }
  }

  if (!trimmed.startsWith('/') || trimmed.startsWith('//')) return undefined

  try {
    const parsed = new URL(trimmed, getAuthRedirectBaseOrigin())
    if (parsed.origin !== getAuthRedirectBaseOrigin()) return undefined

    const target = `${parsed.pathname}${parsed.search}${parsed.hash}`
    if (isSafeAppRedirectPath(parsed.pathname)) {
      return target
    }
  } catch {
    return undefined
  }

  return undefined
}

export function isServerHandledRedirect(redirect?: string): boolean {
  const safeRedirect = getSafeAuthRedirect(redirect)
  if (!safeRedirect) return false
  return isServerHandledAuthRedirectPath(
    new URL(safeRedirect, getAuthRedirectBaseOrigin()).pathname
  )
}
