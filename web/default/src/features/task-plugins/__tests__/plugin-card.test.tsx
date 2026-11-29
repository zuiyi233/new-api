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
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, test, vi } from 'vitest'
import { PluginCard } from '../components/plugin-card'
import type { TaskPluginListItem } from '../types'

// @lobehub/icons transitively imports @emoji-mart JSON assets that vitest's
// externalized ESM loader rejects. Icon rendering is irrelevant to the card
// layout contracts under test, so the icon loader boundary is stubbed.
vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: () => null,
}))

beforeAll(async () => {
  await i18n.changeLanguage('en')
})

afterEach(() => {
  cleanup()
})

function makeItem(overrides?: Partial<TaskPluginListItem>): TaskPluginListItem {
  return {
    meta: {
      apiVersion: 1,
      key: 'kling',
      name: 'Kling',
      version: '1.2.3',
      author: { name: 'acme' },
      models: ['kling-v1', 'kling-v2'],
      fetchMode: 'proxy',
      description: { en: 'Generate videos with Kling.' },
    },
    source: 'factory',
    enabled: true,
    active: true,
    source_hash: '',
    remark: '',
    runtime_status: 'registered',
    channel_count: 0,
    in_flight_count: 0,
    ...overrides,
  } as TaskPluginListItem
}

function Harness({
  item,
  onToggle,
}: {
  item: TaskPluginListItem
  onToggle: () => void
}) {
  const columns: ColumnDef<TaskPluginListItem, unknown>[] = [
    { id: 'source', cell: () => 'source-badge' },
    { id: 'parts', cell: () => 'parts-badge' },
    { id: 'runtime', cell: () => 'runtime-badge' },
    {
      id: 'enabled',
      cell: () => (
        <button type='button' onClick={onToggle}>
          enable-switch
        </button>
      ),
    },
    { id: 'actions', cell: () => 'actions-menu' },
  ]
  const table = useReactTable({
    data: [item],
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  return <PluginCard row={table.getRowModel().rows[0]} />
}

describe('PluginCard', () => {
  test('reuses the source and parts column cells inside the card', () => {
    render(<Harness item={makeItem()} onToggle={() => {}} />)

    const badges = document.querySelectorAll('.flex-wrap')
    const badgeText = [...badges]
      .map((node) => node.textContent)
      .find((text) => text?.includes('source-badge'))

    expect(badgeText).toContain('source-badge')
    expect(badgeText).toContain('parts-badge')
    expect(badgeText).toContain('v1.2.3')
  })

  test('the enable switch stays operable in the card', () => {
    const onToggle = vi.fn()
    render(<Harness item={makeItem()} onToggle={onToggle} />)

    const switchButton = screen.getByText('enable-switch')
    expect(screen.getByText('Enabled')).toBeTruthy()
    fireEvent.click(switchButton)
    expect(onToggle).toHaveBeenCalledTimes(1)
  })

  test('names the bound models instead of counting them', () => {
    render(<Harness item={makeItem()} onToggle={() => {}} />)

    expect(screen.getByText('Models')).toBeTruthy()
    expect(screen.getByText('kling-v1')).toBeTruthy()
    expect(screen.getByText('kling-v2')).toBeTruthy()
  })

  test('caps the model chips at four and counts the rest', () => {
    render(
      <Harness
        item={makeItem({
          meta: {
            ...makeItem().meta,
            models: ['a', 'b', 'c', 'd', 'e', 'f'],
          },
        })}
        onToggle={() => {}}
      />
    )

    for (const model of ['a', 'b', 'c', 'd']) {
      expect(screen.getByText(model)).toBeTruthy()
    }
    expect(screen.queryByText('e')).toBeNull()
    expect(screen.getByText('+2').getAttribute('title')).toBe('e, f')
  })

  test('keeps the description clamped and labels the version for assistive tech', () => {
    render(<Harness item={makeItem()} onToggle={() => {}} />)

    const description = screen.getByText('Generate videos with Kling.')
    expect(description.className).toContain('line-clamp-2')
    expect(screen.getByLabelText('Active version 1.2.3')).toBeTruthy()
  })
})
