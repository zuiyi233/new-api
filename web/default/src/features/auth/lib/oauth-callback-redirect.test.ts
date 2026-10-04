/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or (at your
option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.
*/
import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { getOAuthRedirectPath } from './oauth-callback-response.ts'

describe('getOAuthRedirectPath', () => {
  test('reads the backend redirect path from a successful login response', () => {
    assert.equal(
      getOAuthRedirectPath({
        success: true,
        data: {
          id: 7,
          username: 'oauth-user',
          role: 1,
          redirect_path: '/oauth/authorize?state=opaque',
        },
      }),
      '/oauth/authorize?state=opaque'
    )
  })

  test('does not use redirect paths from failed or malformed responses', () => {
    assert.equal(
      getOAuthRedirectPath({
        success: false,
        data: { redirect_path: '/dashboard' },
      }),
      undefined
    )
    assert.equal(
      getOAuthRedirectPath({
        success: true,
        data: { redirect_path: 42 },
      }),
      undefined
    )
  })

  test('keeps the path even when the login user payload needs fallback hydration', () => {
    assert.equal(
      getOAuthRedirectPath({
        success: true,
        data: { redirect_path: '/dashboard?from=oauth' },
      }),
      '/dashboard?from=oauth'
    )
  })
})
