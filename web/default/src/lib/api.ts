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
import axios, { type AxiosRequestConfig } from 'axios'
import { t } from 'i18next'
import { toast } from 'sonner'
import { getServerMessage } from '@/lib/server-error-message'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

declare module 'axios' {
  export interface AxiosRequestConfig {
    skipBusinessError?: boolean
    skipErrorHandler?: boolean
    disableDuplicate?: boolean
    skipAuthRefresh?: boolean
    authRetry?: boolean
  }
}

export type ApiRequestConfig = AxiosRequestConfig

// ============================================================================
// Axios Instance Configuration
// ============================================================================

// Base URL: empty string for same-origin API requests
const baseURL = ''

// Create axios instance with default config
export const api = axios.create({
  baseURL,
  withCredentials: true, // Include cookies in cross-origin requests
  headers: {
    'Cache-Control': 'no-store', // Prevent caching
  },
})

// ============================================================================
// Session Refresh
// ============================================================================

// Shared in-flight refresh so concurrent 401s only trigger one refresh request.
let refreshPromise: Promise<'authenticated' | 'anonymous' | 'transient_error'> | null =
  null

function isAuthBundle(value: unknown): value is AuthBundle {
  if (!value || typeof value !== 'object') return false
  const bundle = value as Partial<AuthBundle>
  return (
    typeof bundle.access_token === 'string' &&
    bundle.access_token.length > 0 &&
    typeof bundle.access_expires_at === 'number' &&
    Number.isFinite(bundle.access_expires_at) &&
    bundle.access_expires_at > 0 &&
    !!bundle.session &&
    typeof bundle.session.sid === 'string' &&
    bundle.session.sid.length > 0 &&
    !!bundle.user &&
    typeof bundle.user.id === 'number' &&
    typeof bundle.user.username === 'string'
  )
}

/**
 * Refresh the dashboard session using the httpOnly refresh cookie
 * (`POST /api/user/auth/refresh`) and store the new access token bundle.
 *
 * The new backend (rc.41+) authenticates dashboard requests via
 * `Authorization: Bearer <access_token>`; the refresh cookie alone is not
 * accepted by `UserAuth()`, so every authenticated request depends on this
 * refresh succeeding when the in-memory access token is missing or expired.
 */
export async function refreshAuthentication(): Promise<
  'authenticated' | 'anonymous' | 'transient_error'
> {
  if (!refreshPromise) {
    refreshPromise = (async () => {
      const auth = useAuthStore.getState().auth
      try {
        const res = await api.post(
          '/api/user/auth/refresh',
          undefined,
          {
            headers: auth.session?.sid
              ? { 'X-Auth-Session': auth.session.sid }
              : undefined,
            skipAuthRefresh: true,
            skipErrorHandler: true,
          }
        )
        if (res.data?.success && isAuthBundle(res.data.data)) {
          useAuthStore.getState().auth.setBundle(res.data.data)
          return 'authenticated'
        }
        if (res.status === 401) {
          useAuthStore.getState().auth.reset()
          return 'anonymous'
        }
        return 'transient_error'
      } catch (error) {
        const status = (error as { response?: { status?: number } })?.response
          ?.status
        if (status === 401) {
          useAuthStore.getState().auth.reset()
          return 'anonymous'
        }
        return 'transient_error'
      } finally {
        refreshPromise = null
      }
    })()
  }
  return refreshPromise
}

function redirectToSignIn(): void {
  if (
    typeof window !== 'undefined' &&
    window.location.pathname !== '/sign-in'
  ) {
    window.location.replace('/sign-in')
  }
}

// ============================================================================
// Request Deduplication
// ============================================================================

// Deduplicate concurrent GET requests to the same URL
// Prevents multiple identical requests from being sent simultaneously
const inFlightGet = new Map<string, Promise<unknown>>()
const originalGet = api.get.bind(api)

api.get = ((url: string, config: ApiRequestConfig = {}) => {
  const disableDuplicate = config.disableDuplicate
  if (disableDuplicate) return originalGet(url, config)

  const params = config.params ? JSON.stringify(config.params) : '{}'
  const key = `${url}?${params}`

  // Return existing in-flight request if available
  if (inFlightGet.has(key)) return inFlightGet.get(key)!

  // Create new request and clean up after completion
  const req = originalGet(url, config).finally(() => inFlightGet.delete(key))
  inFlightGet.set(key, req)
  return req
}) as typeof api.get

// ============================================================================
// Response Interceptor
// ============================================================================

// Handle business logic errors and HTTP errors globally
api.interceptors.response.use(
  (response) => {
    const skipBusiness = response.config.skipBusinessError

    // Unified business response format: { success, message, data }
    if (
      !skipBusiness &&
      response &&
      response.data &&
      typeof response.data.success === 'boolean'
    ) {
      if (!response.data.success) {
        // Show error toast for business failures
        const msg = getServerMessage(response.data) || t('Request failed')
        toast.error(msg)
      }
    }
    return response
  },
  async (error) => {
    const config = error?.config as ApiRequestConfig | undefined
    const skip = error?.config?.skipErrorHandler
    const status = error?.response?.status

    if (status === 401) {
      if (config && !config.skipAuthRefresh && !config.authRetry) {
        // Try to refresh the session once, then replay the failed request.
        config.authRetry = true
        const outcome = await refreshAuthentication()
        if (outcome === 'authenticated') {
          const accessToken = useAuthStore.getState().auth.accessToken
          if (accessToken) {
            config.headers = {
              ...config.headers,
              Authorization: `Bearer ${accessToken}`,
            }
          }
          return api.request(config)
        }
        if (outcome === 'anonymous' || outcome === 'transient_error') {
          try {
            useAuthStore.getState().auth.reset()
          } catch {
            /* empty */
          }
          if (!skip) {
            toast.error(t('Session expired!'))
          }
          redirectToSignIn()
        }
      } else if (config?.authRetry) {
        try {
          useAuthStore.getState().auth.reset()
        } catch {
          /* empty */
        }
        if (!skip) {
          toast.error(t('Session expired!'))
        }
        redirectToSignIn()
      } else if (!skip) {
        try {
          useAuthStore.getState().auth.reset()
        } catch {
          /* empty */
        }
        toast.error(t('Session expired!'))
      }
    } else if (!skip) {
      // Other errors: show error message from response or default
      const msg =
        getServerMessage(error?.response?.data) ||
        error?.message ||
        t('Request failed')
      toast.error(msg)
    }
    return Promise.reject(error)
  }
)

// ============================================================================
// Common Headers Utility
// ============================================================================

/**
 * Get user ID from localStorage
 */
function getUserId(): string | null {
  try {
    if (typeof window !== 'undefined') {
      const cachedUid = window.localStorage.getItem('uid')?.trim()
      if (cachedUid) {
        return cachedUid
      }

      const authUserId = useAuthStore.getState().auth.user?.id
      if (typeof authUserId === 'number') {
        const resolved = String(authUserId).trim()
        if (resolved) {
          window.localStorage.setItem('uid', resolved)
          return resolved
        }
      }

      const rawUser = window.localStorage.getItem('user')
      if (rawUser) {
        const parsed = JSON.parse(rawUser) as { id?: unknown }
        const parsedId = parsed?.id
        if (
          typeof parsedId === 'number' ||
          (typeof parsedId === 'string' && parsedId.trim() !== '')
        ) {
          const resolved = String(parsedId).trim()
          if (resolved) {
            window.localStorage.setItem('uid', resolved)
            return resolved
          }
        }
      }
    }
  } catch {
    /* empty */
  }
  return null
}

/**
 * Get common request headers (for both axios and SSE requests)
 */
export function getCommonHeaders(): Record<string, string> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }

  const uid = getUserId()
  if (uid) {
    headers['New-Api-User'] = uid
  }

  return headers
}

// ============================================================================
// Request Interceptor
// ============================================================================

// Attach the dashboard session access token for rc.41+ UserAuth()-protected
// routes. The backend requires `Authorization: Bearer <access_token>`; the
// legacy `New-Api-User` header is kept for backward-compatible endpoints.
api.interceptors.request.use((config) => {
  const accessToken = useAuthStore.getState().auth.accessToken
  if (accessToken) {
    ;(config.headers as Record<string, string>)['Authorization'] =
      `Bearer ${accessToken}`
  }
  const uid = getUserId()
  if (uid) {
    // Custom header for user identification
    ;(config.headers as Record<string, string>)['New-Api-User'] = uid
  }
  return config
})

// ============================================================================
// Common API Functions
// ============================================================================

// ----------------------------------------------------------------------------
// User APIs
// ----------------------------------------------------------------------------

// Get current user info
export async function getSelf() {
  const res = await api.get('/api/user/self', {
    // Avoid global 401 toast during guards/preloads
    skipErrorHandler: true,
  })
  return res.data
}

// Get user available models
export async function getUserModels(): Promise<{
  success: boolean
  message?: string
  data?: string[]
}> {
  const res = await api.get('/api/user/models')
  return res.data
}

// Get user groups with descriptions and ratios
export async function getUserGroups(): Promise<{
  success: boolean
  message?: string
  data?: Record<string, { desc: string; ratio: number | string }>
}> {
  const res = await api.get('/api/user/self/groups')
  return res.data
}

// ----------------------------------------------------------------------------
// System APIs
// ----------------------------------------------------------------------------

// Get system status
export async function getStatus() {
  const res = await api.get('/api/status')
  return res.data?.data as Record<string, unknown>
}

// Get system notice
export async function getNotice(): Promise<{
  success: boolean
  message?: string
  data?: string
}> {
  const res = await api.get('/api/notice')
  return res.data
}

// ----------------------------------------------------------------------------
// 2FA Management APIs
// ----------------------------------------------------------------------------

// Get 2FA status
export async function get2FAStatus() {
  const res = await api.get('/api/user/2fa/status')
  return res.data
}

// Setup 2FA
export async function setup2FA() {
  const res = await api.post('/api/user/2fa/setup')
  return res.data
}

// Enable 2FA with verification code
export async function enable2FA(code: string) {
  const res = await api.post('/api/user/2fa/enable', { code })
  return res.data
}

// Disable 2FA with verification code
export async function disable2FA(code: string) {
  const res = await api.post('/api/user/2fa/disable', { code })
  return res.data
}

// Regenerate 2FA backup codes
export async function regenerate2FABackupCodes(code: string) {
  const res = await api.post('/api/user/2fa/backup_codes', { code })
  return res.data
}
