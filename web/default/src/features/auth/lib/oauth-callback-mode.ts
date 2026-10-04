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
 * Distinguishes account binding callbacks from ordinary OAuth logins.
 *
 * A live window.opener is not enough evidence of a binding flow: a login tab
 * opened by an external link can keep an opener through the provider redirect.
 * Binding popups are marked while they are still same-origin about:blank
 * windows, so the callback can require a provider and state-specific marker.
 */

const OAUTH_BIND_FLOW_KEY_PREFIX = 'oauth_bind_flow:'

/** Minimal sessionStorage shape so the mode decision remains easy to test. */
export interface OAuthModeStorage {
  getItem: (key: string) => string | null
  setItem: (key: string, value: string) => void
}

/** Minimal owner shape for safely accessing sessionStorage. */
export interface OAuthSessionStorageOwner {
  readonly sessionStorage: OAuthModeStorage
}

/** Minimal shape of window.opener used by the callback mode decision. */
export interface OAuthModeOpener {
  readonly closed: boolean
}

export interface OAuthCallbackModeContext {
  opener: OAuthModeOpener | null | undefined
  storage: OAuthModeStorage | null | undefined
}

export type OAuthCallbackMode = 'login' | 'bind'

/** Access sessionStorage without letting browser privacy settings throw. */
export function getOAuthSessionStorage(
  owner: OAuthSessionStorageOwner | null | undefined
): OAuthModeStorage | null {
  try {
    return owner?.sessionStorage ?? null
  } catch {
    return null
  }
}

/**
 * Mark a freshly opened same-origin popup before it is navigated to OAuth.
 * The read-back verifies that storage is actually writable in this browser.
 */
export function markOAuthBindPopup(
  storage: OAuthModeStorage | null | undefined,
  provider: string,
  state: string
): boolean {
  if (!storage || !provider || !state) return false

  try {
    const key = `${OAUTH_BIND_FLOW_KEY_PREFIX}${provider}`
    storage.setItem(key, state)
    return storage.getItem(key) === state
  } catch {
    return false
  }
}

function hasLiveOAuthOpener(
  opener: OAuthModeOpener | null | undefined
): boolean {
  try {
    return opener != null && opener.closed === false
  } catch {
    return false
  }
}

/**
 * Resolve the callback mode. Ambiguous callbacks deliberately fall back to
 * login because login can recover on its own while a false bind can hang.
 */
export function resolveOAuthCallbackMode(
  provider: string,
  state: string,
  context: OAuthCallbackModeContext
): OAuthCallbackMode {
  if (!provider || !state) {
    return 'login'
  }

  try {
    const { opener, storage } = context
    if (!hasLiveOAuthOpener(opener) || !storage) return 'login'

    return storage.getItem(`${OAUTH_BIND_FLOW_KEY_PREFIX}${provider}`) === state
      ? 'bind'
      : 'login'
  } catch {
    return 'login'
  }
}
