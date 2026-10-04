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
import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import {
  getOAuthSessionStorage,
  markOAuthBindPopup,
  resolveOAuthCallbackMode,
  type OAuthModeStorage,
} from '../oauth-callback-mode.ts'
import {
  getOAuthLoginUser,
  isOAuthBindResponse,
} from '../oauth-callback-response.ts'

function fakeStorage(initial: Record<string, string> = {}): OAuthModeStorage {
  const data = new Map(Object.entries(initial))
  return {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => void data.set(key, value),
  }
}

const liveOpener = { closed: false }
const bindState = 'bind-state'

describe('resolveOAuthCallbackMode', () => {
  test('requires the matching provider and state marker', () => {
    const storage = fakeStorage()

    assert.equal(markOAuthBindPopup(storage, 'oidc', bindState), true)
    assert.equal(
      resolveOAuthCallbackMode('oidc', bindState, {
        opener: liveOpener,
        storage,
      }),
      'bind'
    )
  })

  test('a foreign opener without a marker stays a login flow', () => {
    assert.equal(
      resolveOAuthCallbackMode('oidc', bindState, {
        opener: liveOpener,
        storage: fakeStorage(),
      }),
      'login'
    )
  })

  test('a marker for another provider stays a login flow', () => {
    const storage = fakeStorage()
    markOAuthBindPopup(storage, 'github', bindState)

    assert.equal(
      resolveOAuthCallbackMode('oidc', bindState, {
        opener: liveOpener,
        storage,
      }),
      'login'
    )
  })

  test('a stale state marker stays a login flow', () => {
    const storage = fakeStorage()
    markOAuthBindPopup(storage, 'oidc', 'previous-state')

    assert.equal(
      resolveOAuthCallbackMode('oidc', bindState, {
        opener: liveOpener,
        storage,
      }),
      'login'
    )
  })

  test('missing, closed, or unreadable opener falls back to login', () => {
    const storage = fakeStorage()
    markOAuthBindPopup(storage, 'oidc', bindState)

    assert.equal(
      resolveOAuthCallbackMode('oidc', bindState, {
        opener: null,
        storage,
      }),
      'login'
    )
    assert.equal(
      resolveOAuthCallbackMode('oidc', bindState, {
        opener: { closed: true },
        storage,
      }),
      'login'
    )
    assert.equal(
      resolveOAuthCallbackMode('oidc', bindState, {
        get opener(): never {
          throw new Error('blocked')
        },
        storage,
      }),
      'login'
    )
  })
})

describe('OAuth callback response contract', () => {
  test('recognizes a bind success from data.action', () => {
    const response = {
      success: true,
      message: 'Binding successful',
      data: { action: 'bind' as const },
    }

    assert.equal(isOAuthBindResponse(response), true)
    assert.equal(getOAuthLoginUser(response), null)
  })

  test('keeps ordinary login data as an AuthUser', () => {
    const user = { id: 42, username: 'oauth-user', role: 1 }
    const response = {
      success: true,
      message: 'Signed in successfully',
      data: user,
    }

    assert.equal(isOAuthBindResponse(response), false)
    assert.deepEqual(getOAuthLoginUser(response), user)
  })

  test('does not expose a user for a failed bind response', () => {
    const response = {
      success: false,
      message: 'This OAuth account is already bound',
    }

    assert.equal(isOAuthBindResponse(response), false)
    assert.equal(getOAuthLoginUser(response), null)
  })
})

describe('OAuth bind popup storage', () => {
  test('sessionStorage access failures are contained', () => {
    const owner = {
      get sessionStorage(): OAuthModeStorage {
        throw new Error('blocked')
      },
    }

    assert.equal(getOAuthSessionStorage(owner), null)
  })

  test('write and read failures do not authorize binding', () => {
    const writeFailure: OAuthModeStorage = {
      getItem: () => null,
      setItem: () => {
        throw new Error('blocked')
      },
    }
    const readFailure: OAuthModeStorage = {
      getItem: () => {
        throw new Error('blocked')
      },
      setItem: () => undefined,
    }
    const mismatchedRead: OAuthModeStorage = {
      getItem: () => 'different-state',
      setItem: () => undefined,
    }

    assert.equal(markOAuthBindPopup(null, 'oidc', bindState), false)
    assert.equal(markOAuthBindPopup(writeFailure, 'oidc', bindState), false)
    assert.equal(markOAuthBindPopup(readFailure, 'oidc', bindState), false)
    assert.equal(markOAuthBindPopup(mismatchedRead, 'oidc', bindState), false)
  })
})
