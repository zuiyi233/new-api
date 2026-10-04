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
  getOAuthLoginUser,
  isOAuthBindResponse,
  parseOAuthCallbackResponse,
} from '../oauth-callback-response.ts'

describe('parseOAuthCallbackResponse', () => {
  test('preserves the backend response envelope', () => {
    const data = { action: 'bind' as const }

    assert.deepEqual(
      parseOAuthCallbackResponse({
        success: true,
        message: 'Binding successful',
        data,
      }),
      {
        success: true,
        message: 'Binding successful',
        data,
      }
    )
  })

  test('rejects malformed envelopes before classification', () => {
    const malformedValues: unknown[] = [
      null,
      [],
      'oauth response',
      { success: 'true', data: {} },
      { success: true, message: [] },
    ]

    for (const value of malformedValues) {
      assert.equal(parseOAuthCallbackResponse(value), null)
    }
  })
})

describe('OAuth callback response classification', () => {
  test('recognizes a bind success from structured data.action', () => {
    assert.equal(
      isOAuthBindResponse({
        success: true,
        message: 'translated bind message',
        data: { action: 'bind' },
      }),
      true
    )
    assert.equal(
      isOAuthBindResponse({
        success: true,
        message: 'another translated message',
        data: { action: 'bind' },
      }),
      true
    )
  })

  test('keeps a structurally valid login user', () => {
    const user = { id: 42, username: 'oauth-user', role: 1 }

    assert.equal(isOAuthBindResponse({ success: true, data: user }), false)
    assert.deepEqual(
      getOAuthLoginUser({
        success: true,
        message: 'Signed in successfully',
        data: user,
      }),
      user
    )
  })

  test('rejects strings, arrays, and incomplete users', () => {
    const malformedData: unknown[] = [
      'oauth-user',
      ['oauth-user'],
      { id: '42', username: 'oauth-user', role: 1 },
      { id: 42, username: 'oauth-user', role: '1' },
      { id: 42, role: 1 },
    ]

    for (const data of malformedData) {
      const response = { success: true, data }
      assert.equal(isOAuthBindResponse(response), false)
      assert.equal(getOAuthLoginUser(response), null)
    }
  })

  test('does not expose a user for failed or malformed bind responses', () => {
    assert.equal(
      getOAuthLoginUser({
        success: false,
        message: 'This OAuth account is already bound',
        data: { id: 42, username: 'oauth-user', role: 1 },
      }),
      null
    )
    assert.equal(isOAuthBindResponse({ success: true, data: ['bind'] }), false)
    assert.equal(isOAuthBindResponse({ success: true, data: 'bind' }), false)
  })
})
