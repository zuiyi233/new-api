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
import type { Cell, Table } from '@tanstack/react-table'
import { describe, expect, test } from 'vitest'
import { getCellLabel, tableHasCompactMeta } from '../card-cell-utils'

function fakeCell(columnDef: {
  header?: unknown
  meta?: Record<string, unknown>
}): Cell<unknown, unknown> {
  return { column: { columnDef } } as unknown as Cell<unknown, unknown>
}

function fakeTable(
  columns: { meta?: Record<string, unknown> }[]
): Table<unknown> {
  return {
    getVisibleLeafColumns: () => columns.map((c) => ({ columnDef: c })),
  } as unknown as Table<unknown>
}

describe('getCellLabel', () => {
  test('uses a string header as the card field label', () => {
    expect(getCellLabel(fakeCell({ header: 'Source' }))).toBe('Source')
  })

  test('falls back to the column meta label for rendered headers', () => {
    expect(
      getCellLabel(fakeCell({ header: () => null, meta: { label: 'Source' } }))
    ).toBe('Source')
  })

  test('returns null when the column names no label', () => {
    expect(getCellLabel(fakeCell({ header: () => null }))).toBeNull()
  })
})

describe('tableHasCompactMeta', () => {
  test('is true when a visible column declares the card title hook', () => {
    expect(
      tableHasCompactMeta(fakeTable([{ meta: { mobileTitle: true } }]))
    ).toBe(true)
  })

  test('is true when a visible column declares the card badge hook', () => {
    expect(
      tableHasCompactMeta(fakeTable([{ meta: { mobileBadge: true } }]))
    ).toBe(true)
  })

  test('is false when no visible column declares a card hook', () => {
    expect(
      tableHasCompactMeta(
        fakeTable([{ meta: { label: 'Source' } }, { meta: undefined }])
      )
    ).toBe(false)
  })
})
