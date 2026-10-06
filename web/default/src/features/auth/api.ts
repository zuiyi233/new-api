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
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import type {
  LoginPayload,
  LoginResponse,
  Login2FAResponse,
  TwoFAPayload,
  RegisterPayload,
  ApiResponse,
} from './types'

// ============================================================================
// Authentication APIs
// ============================================================================

// ----------------------------------------------------------------------------
// Login & Logout
// ----------------------------------------------------------------------------

// User login with username and password
export async function login(payload: LoginPayload) {
  const turnstile = payload.turnstile ?? ''
  const res = await api.post<LoginResponse>(
    `/api/user/login?turnstile=${turnstile}`,
    {
      username: payload.username,
      password: payload.password,
    },
    { skipAuthRefresh: true }
  )
  return res.data
}

/**
 * Complete a login that requires step-up verification.
 *
 * rc.41+ backend contract: the password login returns a `LoginChallenge`
 * (`{ require_verification, flow_token, expires_at, methods }`); the code is
 * then exchanged at `POST /api/user/login/verify` which returns the session
 * bundle (`access_token` / `session` / `user`).
 */
export async function verifyLogin(
  flowToken: string,
  code: string,
  method: '2fa' = '2fa'
): Promise<Login2FAResponse> {
  const res = await api.post<Login2FAResponse>(
    '/api/user/login/verify',
    {
      flow_token: flowToken,
      method,
      code: code.trim(),
    },
    { skipAuthRefresh: true }
  )
  return res.data
}

// Two-factor authentication login (legacy contract kept for callers that
// already hold a flow token; the backend route delegates to login/verify)
export async function login2fa(payload: TwoFAPayload): Promise<Login2FAResponse> {
  const pending = useAuthStore.getState().auth.pendingLoginVerification
  if (!pending?.challenge.flow_token) {
    return { success: false, message: 'Login verification flow is missing' }
  }
  return verifyLogin(pending.challenge.flow_token, payload.code)
}

// User logout
export async function logout(): Promise<ApiResponse> {
  const sid = useAuthStore.getState().auth.session?.sid
  const res = await api.post(
    '/api/user/auth/logout',
    undefined,
    {
      headers: sid ? { 'X-Auth-Session': sid } : undefined,
      skipAuthRefresh: true,
      skipErrorHandler: true,
    }
  )
  return res.data
}

// ----------------------------------------------------------------------------
// Password Management
// ----------------------------------------------------------------------------

// Send password reset email
export async function sendPasswordResetEmail(
  email: string,
  turnstile?: string
): Promise<ApiResponse> {
  const res = await api.get('/api/reset_password', {
    params: { email, turnstile },
  })
  return res.data
}

// ----------------------------------------------------------------------------
// OAuth
// ----------------------------------------------------------------------------

// Start GitHub OAuth flow
export async function githubOAuthStart(clientId: string, state: string) {
  const url = `https://github.com/login/oauth/authorize?client_id=${clientId}&state=${state}&scope=user:email`
  window.open(url)
}

// Get OAuth state for CSRF protection
export async function getOAuthState(
  provider: string,
  continuePath?: string,
  flow: 'login' | 'bind' = 'login'
): Promise<string> {
  void continuePath
  const aff =
    typeof window !== 'undefined' ? (localStorage.getItem('aff') ?? '') : ''
  // rc.41+ backend: POST /api/oauth/state with { provider, intent, aff }
  // returns { flow_token, expires_at } (plus authorization_url for Telegram).
  const res = await api.post(
    '/api/oauth/state',
    {
      provider,
      intent: flow,
      ...(aff ? { aff } : {}),
    },
    { skipAuthRefresh: flow === 'login' }
  )
  const data = res.data
  if (data?.success) {
    if (typeof data.data === 'string') return data.data
    if (typeof data.data?.flow_token === 'string') return data.data.flow_token
  }
  return ''
}

// WeChat login by authorization code
export async function wechatLoginByCode(code: string): Promise<ApiResponse> {
  const res = await api.get('/api/oauth/wechat', { params: { code } })
  return res.data
}

// Telegram Login Widget callback → backend verification
export async function telegramLogin(
  params: Record<string, string | number>
): Promise<ApiResponse> {
  const res = await api.get('/api/oauth/telegram/login', { params })
  return res.data
}

// ----------------------------------------------------------------------------
// Registration
// ----------------------------------------------------------------------------

// User registration
export async function register(payload: RegisterPayload): Promise<ApiResponse> {
  const res = await api.post(`/api/user/register`, payload, {
    params: { turnstile: payload.turnstile ?? '' },
  })
  return res.data
}

// Send email verification code
export async function sendEmailVerification(
  email: string,
  registrationCode?: string,
  turnstile?: string
): Promise<ApiResponse> {
  const res = await api.get('/api/verification', {
    params: { email, registration_code: registrationCode, turnstile },
  })
  return res.data
}

// Bind email to OAuth account
export async function bindEmail(
  email: string,
  code: string
): Promise<ApiResponse> {
  const res = await api.post('/api/oauth/email/bind', {
    email,
    code,
  })
  return res.data
}
