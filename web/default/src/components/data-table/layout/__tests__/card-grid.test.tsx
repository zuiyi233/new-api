// @vitest-environment jsdom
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
import {
  getCoreRowModel,
  useReactTable,
  type ColumnDef,
} from '@tanstack/react-table'
import i18n from '@/i18n/config'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, test } from 'vitest'
import { DataTableCardGrid } from '../card-grid'

beforeAll(async () => {
  await i18n.changeLanguage('en')
})

afterEach(() => {
  cleanup()
})

type Item = { id: string; name: string }

const columns: ColumnDef<Item, unknown>[] = [
  { id: 'name', accessorKey: 'name' },
]

function Grid({ data, custom }: { data: Item[]; custom?: boolean }) {
  const table = useReactTable({
    data,
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  return (
    <DataTableCardGrid
      table={table}
      renderCard={
        custom ? (row) => <span>card-{row.original.name}</span> : undefined
      }
    />
  )
}

describe('DataTableCardGrid', () => {
  test('renders one card per row', () => {
    const { container } = render(
      <Grid
        data={[
          { id: '1', name: 'alpha' },
          { id: '2', name: 'beta' },
        ]}
      />
    )

    const cards = container.querySelectorAll('[data-slot="data-table-card"]')
    expect(cards.length).toBe(2)
    expect(cards[0].textContent).toContain('alpha')
    expect(cards[1].textContent).toContain('beta')
  })

  test('a custom renderCard replaces the generic content', () => {
    render(<Grid data={[{ id: '1', name: 'alpha' }]} custom />)

    expect(screen.getByText('card-alpha')).toBeTruthy()
  })

  test('renders the empty state when there are no rows', () => {
    render(<Grid data={[]} />)

    expect(screen.getByText('No Data')).toBeTruthy()
  })
})
