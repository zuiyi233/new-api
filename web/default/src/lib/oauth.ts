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
import { toast } from 'sonner'
import {
  getOAuthSessionStorage,
  markOAuthBindPopup,
} from '@/features/auth/lib/oauth-callback-mode'
import type { CustomOAuthProviderInfo } from '@/features/auth/types'
import { api } from './api'

export function parseAbsoluteHttpUrl(value: string): URL {
  const url = new URL(value)
  if (
    (url.protocol !== 'http:' && url.protocol !== 'https:') ||
    !url.host ||
    url.username ||
    url.password
  ) {
    throw new Error('OAuth authorization endpoint must use http or https')
  }
  return url
}

export function isAbsoluteHttpUrl(value: string): boolean {
  try {
    parseAbsoluteHttpUrl(value)
    return true
  } catch {
    return false
  }
}

export function isOptionalAbsoluteHttpUrl(value: string): boolean {
  return value.trim() === '' || isAbsoluteHttpUrl(value)
}

// ============================================================================
// OAuth URL Builders
// ============================================================================

/**
 * Custom OAuth binding record returned by the backend binding endpoints.
 *
 * Mirrors the backend `UserOAuthBindingResponse` contract
 * (`controller/custom_oauth.go`): provider identifiers are numeric, and the
 * upstream identity is reported as `provider_user_id`.
 */
export interface CustomOAuthBinding {
  provider_id: number
  provider_name: string
  provider_slug: string
  provider_icon: string
  provider_user_id: string
}

/**
 * Index custom OAuth bindings by their numeric provider id for O(1) lookups.
 */
export function indexCustomOAuthBindings(
  bindings: CustomOAuthBinding[]
): Map<number, CustomOAuthBinding> {
  return new Map(bindings.map((binding) => [binding.provider_id, binding]))
}

/**
 * Build GitHub OAuth URL
 */
export function buildGitHubOAuthUrl(clientId: string, state: string): string {
  return `https://github.com/login/oauth/authorize?client_id=${clientId}&state=${state}&scope=user:email`
}

/**
 * Build Discord OAuth URL
 */
export function buildDiscordOAuthUrl(clientId: string, state: string): string {
  const url = new URL('https://discord.com/oauth2/authorize')
  url.searchParams.set('client_id', clientId)
  url.searchParams.set(
    'redirect_uri',
    `${window.location.origin}/oauth/discord`
  )
  url.searchParams.set('response_type', 'code')
  url.searchParams.set('scope', 'identify+openid')
  url.searchParams.set('state', state)
  return url.toString()
}

/**
 * Build OIDC OAuth URL
 */
export function buildOIDCOAuthUrl(
  authUrl: string,
  clientId: string,
  state: string
): string {
  const url = parseAbsoluteHttpUrl(authUrl)
  url.searchParams.set('client_id', clientId)
  url.searchParams.set('redirect_uri', `${window.location.origin}/oauth/oidc`)
  url.searchParams.set('response_type', 'code')
  url.searchParams.set('scope', 'openid profile email')
  url.searchParams.set('state', state)
  return url.toString()
}

/**
 * Build LinuxDO OAuth URL
 */
export function buildLinuxDOOAuthUrl(clientId: string, state: string): string {
  return `https://connect.linux.do/oauth2/authorize?response_type=code&client_id=${clientId}&state=${state}`
}

/** Build an authorization URL for a configured custom OAuth provider. */
export function buildCustomOAuthUrl(
  authUrl: string,
  clientId: string,
  state: string,
  slug: string,
  scopes?: string
): string {
  const url = parseAbsoluteHttpUrl(authUrl)
  url.searchParams.set('client_id', clientId)
  url.searchParams.set(
    'redirect_uri',
    `${window.location.origin}/oauth/${slug}`
  )
  url.searchParams.set('response_type', 'code')
  url.searchParams.set('state', state)
  if (scopes) {
    url.searchParams.set('scope', scopes)
  }
  return url.toString()
}

// ============================================================================
// OAuth Helper Functions
// ============================================================================

/**
 * Get OAuth state token
 * Includes affiliate code from localStorage if available
 * rc.41+ backend: POST /api/oauth/state with { provider, intent, aff }.
 */
export async function getOAuthState(
  provider: string,
  flow: 'login' | 'bind' = 'bind'
): Promise<string | null> {
  try {
    const affCode = localStorage.getItem('aff')
    const res = await api.post(
      '/api/oauth/state',
      {
        provider,
        intent: flow,
        ...(affCode && affCode.length > 0 ? { aff: affCode } : {}),
      },
      { skipAuthRefresh: true }
    )
    if (res.data.success) {
      if (typeof res.data.data === 'string') return res.data.data
      if (typeof res.data.data?.flow_token === 'string') {
        return res.data.data.flow_token
      }
    }
    return null
  } catch (error) {
    // eslint-disable-next-line no-console
    console.error('Failed to get OAuth state:', error)
    return null
  }
}

async function startOAuthBinding(
  provider: string,
  buildUrl: (state: string) => string
): Promise<void> {
  // Open before awaiting the state request so browser popup blockers still
  // treat this as a direct consequence of the user's bind click.
  let popup: Window | null
  try {
    popup = window.open('about:blank', '_blank')
  } catch (_error) {
    toast.error(i18next.t('OAuth start failed'))
    return
  }
  if (!popup) {
    toast.error(i18next.t('OAuth start failed'))
    return
  }

  const closePopup = () => {
    try {
      popup.close()
    } catch (_error) {
      void _error
    }
  }

  try {
    const state = await getOAuthState(provider)
    if (!state || popup.closed) {
      throw new Error(i18next.t('OAuth start failed'))
    }

    const marked = markOAuthBindPopup(
      getOAuthSessionStorage(popup),
      provider,
      state
    )
    if (!marked) {
      throw new Error(i18next.t('OAuth start failed'))
    }

    popup.location.replace(buildUrl(state))
  } catch (_error) {
    closePopup()
    toast.error(i18next.t('OAuth start failed'))
  }
}

/**
 * Handle GitHub OAuth binding/login
 */
export async function handleGitHubOAuth(clientId: string): Promise<void> {
  await startOAuthBinding('github', (state) =>
    buildGitHubOAuthUrl(clientId, state)
  )
}

/**
 * Handle Discord OAuth binding/login
 */
export async function handleDiscordOAuth(clientId: string): Promise<void> {
  await startOAuthBinding('discord', (state) =>
    buildDiscordOAuthUrl(clientId, state)
  )
}

/**
 * Handle OIDC OAuth binding/login
 */
export async function handleOIDCOAuth(
  authUrl: string,
  clientId: string
): Promise<void> {
  await startOAuthBinding('oidc', (state) =>
    buildOIDCOAuthUrl(authUrl, clientId, state)
  )
}

/**
 * Handle LinuxDO OAuth binding/login
 */
export async function handleLinuxDOOAuth(clientId: string): Promise<void> {
  await startOAuthBinding('linuxdo', (state) =>
    buildLinuxDOOAuthUrl(clientId, state)
  )
}

/** Handle account binding for a configured custom OAuth provider. */
export async function handleCustomOAuthBinding(
  provider: CustomOAuthProviderInfo
): Promise<void> {
  await startOAuthBinding(provider.slug, (state) =>
    buildCustomOAuthUrl(
      provider.authorization_endpoint,
      provider.client_id,
      state,
      provider.slug,
      provider.scopes
    )
  )
}
