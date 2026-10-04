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
import { describe, expect, test } from 'vitest'
import {
  indexCustomOAuthBindings,
  type CustomOAuthBinding,
} from '@/lib/oauth'

const bindingFixture: CustomOAuthBinding[] = [
  {
    provider_id: 3,
    provider_name: 'GitLab',
    provider_slug: 'gitlab',
    provider_icon: 'https://example.com/gitlab.svg',
    provider_user_id: 'gitlab-user-42',
  },
  {
    provider_id: 7,
    provider_name: 'Keycloak',
    provider_slug: 'keycloak',
    provider_icon: '',
    provider_user_id: 'kc-7f3a',
  },
]

describe('custom OAuth binding contract (116255f)', () => {
  test('indexes bindings by numeric provider id for O(1) lookup', () => {
    const map = indexCustomOAuthBindings(bindingFixture)

    expect(map.size).toBe(2)
    expect(map.get(3)?.provider_user_id).toBe('gitlab-user-42')
    expect(map.get(7)?.provider_name).toBe('Keycloak')
    expect(map.get(8)).toBeUndefined()
  })

  test('provider ids are numbers, not strings, matching the backend contract', () => {
    for (const binding of bindingFixture) {
      expect(typeof binding.provider_id).toBe('number')
      expect(typeof binding.provider_user_id).toBe('string')
    }
    // numeric-keyed lookup must NOT match when coerced to string
    const map = indexCustomOAuthBindings(bindingFixture)
    expect(map.get('3' as unknown as number)).toBeUndefined()
  })

  test('empty binding list yields an empty map', () => {
    const map = indexCustomOAuthBindings([])
    expect(map.size).toBe(0)
  })
})
