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
import { buildSearchUsersQuery } from '../api.ts'

function toRecord(query: string): Record<string, string> {
  return Object.fromEntries(new URLSearchParams(query).entries())
}

describe('buildSearchUsersQuery', () => {
  test('omits sort params when no sorting is requested', () => {
    const query = buildSearchUsersQuery({ keyword: 'alice' })
    const record = toRecord(query)
    assert.equal(record.sort_by, undefined)
    assert.equal(record.sort_order, undefined)
    assert.equal(record.keyword, 'alice')
    assert.equal(record.p, '1')
    assert.equal(record.page_size, '10')
  })

  test('includes sort_by and sort_order when sorting is requested', () => {
    const query = buildSearchUsersQuery({
      keyword: 'alice',
      sort_by: 'quota',
      sort_order: 'asc',
    })
    assert.deepEqual(toRecord(query), {
      keyword: 'alice',
      group: '',
      p: '1',
      page_size: '10',
      sort_by: 'quota',
      sort_order: 'asc',
    })
  })

  test('serializes descending order with a role filter', () => {
    const query = buildSearchUsersQuery({
      role: '10',
      p: 3,
      page_size: 50,
      sort_by: 'created_at',
      sort_order: 'desc',
    })
    const record = toRecord(query)
    assert.equal(record.sort_by, 'created_at')
    assert.equal(record.sort_order, 'desc')
    assert.equal(record.role, '10')
    assert.equal(record.p, '3')
    assert.equal(record.page_size, '50')
  })
})
