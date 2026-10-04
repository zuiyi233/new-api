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
import { buildCustomOAuthUrl, parseAbsoluteHttpUrl } from '@/lib/oauth'
import { customOAuthFormSchema, isAbsoluteHttpUrl } from './types.ts'

const validForm = {
  name: 'Example SSO',
  slug: 'example-sso',
  enabled: true,
  client_id: 'client-id',
  client_secret: 'client-secret',
  authorization_endpoint: 'https://idp.example.com/oauth/authorize',
  token_endpoint: 'https://idp.example.com/oauth/token',
  user_info_endpoint: 'https://idp.example.com/userinfo',
  user_id_field: 'sub',
}

describe('custom OAuth authorization endpoint validation', () => {
  test('accepts absolute http and https URLs', () => {
    assert.equal(isAbsoluteHttpUrl('http://idp.example.com/authorize'), true)
    assert.equal(isAbsoluteHttpUrl('https://idp.example.com/authorize'), true)
    assert.equal(customOAuthFormSchema.safeParse(validForm).success, true)
  })

  test('rejects relative and non-http authorization endpoints', () => {
    for (const value of [
      '/oauth/authorize',
      'ftp://idp.example.com/authorize',
      'javascript:alert(1)',
      'https://',
      'https://user:pass@idp.example.com/authorize',
    ]) {
      assert.equal(isAbsoluteHttpUrl(value), false, value)
      assert.equal(
        customOAuthFormSchema.safeParse({
          ...validForm,
          authorization_endpoint: value,
        }).success,
        false,
        value
      )
    }
  })

  test('rejects unsafe token and user info endpoints', () => {
    for (const field of ['token_endpoint', 'user_info_endpoint'] as const) {
      for (const value of [
        '/oauth/endpoint',
        'ftp://idp.example.com/endpoint',
        'javascript:alert(1)',
        'https://user:pass@idp.example.com/endpoint',
      ]) {
        assert.equal(
          customOAuthFormSchema.safeParse({
            ...validForm,
            [field]: value,
          }).success,
          false,
          `${field}: ${value}`
        )
      }
    }
  })

  test('runtime URL construction accepts only absolute http and https URLs', () => {
    assert.equal(
      parseAbsoluteHttpUrl('https://idp.example.com/authorize').protocol,
      'https:'
    )
    for (const value of [
      '/oauth/authorize',
      'ftp://idp.example.com/authorize',
      'javascript:alert(1)',
      'data:text/plain,oauth',
      'https://user:pass@idp.example.com/authorize',
    ]) {
      assert.throws(() => parseAbsoluteHttpUrl(value), value)
    }

    assert.throws(
      () =>
        buildCustomOAuthUrl(
          'ftp://idp.example.com/authorize',
          'client-id',
          'state',
          'example'
        ),
      /http or https/
    )
  })
})
