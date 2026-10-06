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
import type { AuthBundle, AuthUser } from '@/stores/auth-store'

export interface OAuthCallbackResponse {
  success: boolean
  message?: string
  data?: unknown
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isLoginSession(value: unknown): value is AuthBundle['session'] {
  return (
    isRecord(value) &&
    typeof value.sid === 'string' &&
    value.sid.length > 0
  )
}

/**
 * Return the full login session bundle when the rc.41+ backend answered the
 * OAuth callback with `{ access_token, session, user }` (via writeLoginResponse),
 * so the access token can be applied without an extra refresh round trip.
 */
export function getOAuthLoginBundle(value: unknown): AuthBundle | null {
  const response = parseOAuthCallbackResponse(value)
  if (response?.success !== true || !isRecord(response.data)) return null
  const data = response.data
  if (
    typeof data.access_token === 'string' &&
    data.access_token.length > 0 &&
    typeof data.access_expires_at === 'number' &&
    Number.isFinite(data.access_expires_at) &&
    isAuthUser(data.user) &&
    isLoginSession(data.session)
  ) {
    return {
      access_token: data.access_token,
      token_type: 'Bearer',
      access_expires_at: data.access_expires_at,
      user: data.user,
      session: data.session,
    }
  }
  return null
}

/**
 * Parse the backend business envelope before any response field is consumed.
 * A malformed envelope must not be treated as a successful OAuth response.
 */
export function parseOAuthCallbackResponse(
  value: unknown
): OAuthCallbackResponse | null {
  if (!isRecord(value) || typeof value.success !== 'boolean') return null
  if (value.message !== undefined && typeof value.message !== 'string') {
    return null
  }

  return {
    success: value.success,
    message: value.message,
    data: value.data,
  }
}

function isOAuthBindData(value: unknown): boolean {
  return isRecord(value) && value.action === 'bind'
}

/** Return the backend-validated redirect path attached to a login response. */
export function getOAuthRedirectPath(value: unknown): string | undefined {
  const response = parseOAuthCallbackResponse(value)
  if (response?.success !== true || !isRecord(response.data)) return undefined

  const redirectPath = response.data.redirect_path
  return typeof redirectPath === 'string' ? redirectPath : undefined
}

/** Identify the structured bind response used by the backend envelope. */
export function isOAuthBindResponse(value: unknown): boolean {
  const response = parseOAuthCallbackResponse(value)
  return response?.success === true && isOAuthBindData(response.data)
}

function isAuthUser(value: unknown): value is AuthUser {
  if (!isRecord(value)) return false

  const id = value.id
  const username = value.username
  const role = value.role

  return (
    typeof id === 'number' &&
    Number.isSafeInteger(id) &&
    id > 0 &&
    typeof username === 'string' &&
    username.trim().length > 0 &&
    typeof role === 'number' &&
    Number.isSafeInteger(role)
  )
}

/**
 * Return only a structurally valid login user. In particular, strings and
 * arrays from malformed responses are never passed to the auth store.
 */
export function getOAuthLoginUser(value: unknown): AuthUser | null {
  const response = parseOAuthCallbackResponse(value)
  if (response?.success !== true || isOAuthBindData(response.data)) return null

  return isAuthUser(response.data) ? response.data : null
}
