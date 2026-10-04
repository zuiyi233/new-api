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
import { buildOAuthStateParams } from './oauth-state.ts'

describe('buildOAuthStateParams', () => {
  test('carries a protected-page continue path to the state endpoint', () => {
    assert.deepEqual(
      buildOAuthStateParams('affiliate-code', '/console/topup?plan=pro'),
      {
        aff: 'affiliate-code',
        continue: '/console/topup?plan=pro',
        flow: 'login',
      }
    )
  })

  test('does not add an empty continue parameter for ordinary login', () => {
    assert.deepEqual(buildOAuthStateParams('', undefined), {
      aff: '',
      flow: 'login',
    })
    assert.deepEqual(buildOAuthStateParams('', '', 'bind'), {
      aff: '',
      flow: 'bind',
    })
  })
})
