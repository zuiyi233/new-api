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
import { getOIDCDisplayName } from './oidc-display-name.ts'

describe('getOIDCDisplayName', () => {
  test('uses a trimmed status display name', () => {
    assert.equal(
      getOIDCDisplayName({ oidc_display_name: '  Acme SSO  ' }),
      'Acme SSO'
    )
  })

  test('keeps nested status compatibility and falls back when empty', () => {
    assert.equal(
      getOIDCDisplayName({ data: { oidc_display_name: 'Nested SSO' } }),
      'Nested SSO'
    )
    assert.equal(getOIDCDisplayName({ oidc_display_name: '  ' }), '')
    assert.equal(getOIDCDisplayName(null), '')
  })
})
