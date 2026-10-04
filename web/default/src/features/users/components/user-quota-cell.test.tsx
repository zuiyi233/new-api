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
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it } from 'vitest'

import i18n from '@/i18n/config'

import { UserQuotaCell } from './user-quota-cell'

beforeAll(async () => {
  await i18n.changeLanguage('en')
})

afterEach(() => {
  cleanup()
})

async function hoverToOpenTooltip() {
  const trigger = document.querySelector(
    '[data-slot="tooltip-trigger"]'
  ) as HTMLElement
  if (!trigger) throw new Error('tooltip trigger not found')
  // Base UI Tooltip opens via a rest-delay: pointerEnter records the pointer
  // type, mouseEnter validates it, then mouseMove starts the 600ms rest timer.
  fireEvent.pointerEnter(trigger)
  fireEvent.mouseEnter(trigger)
  fireEvent.mouseMove(trigger)
  await waitFor(() => screen.getByText(/Used:/), { timeout: 3000 })
}

function expectNoNonFiniteText() {
  expect(document.body.textContent).not.toMatch(/NaN|Infinity/)
}

describe('UserQuotaCell non-finite input guard', () => {
  it('renders readable sanitized values for normal quota', async () => {
    render(<UserQuotaCell used={500000} remaining={1500000} />)
    expect(screen.getByText('$3')).toBeDefined()
    expect(screen.getByText('$4')).toBeDefined()
    expectNoNonFiniteText()

    await hoverToOpenTooltip()
    expect(screen.getByText('Used: $1')).toBeDefined()
    expect(screen.getByText('Remaining: $3')).toBeDefined()
    expect(screen.getByText('Total: $4')).toBeDefined()
    expect(screen.getByText('Percentage: 75.0%')).toBeDefined()
    expectNoNonFiniteText()
  })

  it('collapses NaN used to zero in every display point', async () => {
    render(<UserQuotaCell used={Number.NaN} remaining={1500000} />)
    expect(screen.getAllByText('$3')).toHaveLength(2)
    expectNoNonFiniteText()

    await hoverToOpenTooltip()
    expect(screen.getByText('Used: $0')).toBeDefined()
    expect(screen.getByText('Remaining: $3')).toBeDefined()
    expect(screen.getByText('Percentage: 100.0%')).toBeDefined()
    expectNoNonFiniteText()
  })

  it('collapses Infinity remaining to zero instead of rendering garbage', async () => {
    render(<UserQuotaCell used={500000} remaining={Number.POSITIVE_INFINITY} />)
    expect(screen.getByText('$0')).toBeDefined()
    expect(screen.getByText('$1')).toBeDefined()
    expectNoNonFiniteText()

    await hoverToOpenTooltip()
    expect(screen.getByText('Used: $1')).toBeDefined()
    expect(screen.getByText('Remaining: $0')).toBeDefined()
    expect(screen.getByText('Percentage: 0.0%')).toBeDefined()
    expectNoNonFiniteText()
  })

  it('shows the No Quota badge when both values are non-finite', () => {
    render(<UserQuotaCell used={Number.NaN} remaining={Number.NaN} />)
    expect(screen.getByText('No Quota')).toBeDefined()
    expectNoNonFiniteText()
  })

  it('renders huge safe-integer quota without NaN/Infinity', async () => {
    render(
      <UserQuotaCell
        used={Number.MAX_SAFE_INTEGER}
        remaining={Number.MAX_SAFE_INTEGER}
      />
    )
    const formatted = '$18,014,398,509.48'
    expect(screen.getAllByText(formatted)).toHaveLength(2)
    expectNoNonFiniteText()

    await hoverToOpenTooltip()
    expect(screen.getByText(`Used: ${formatted}`)).toBeDefined()
    expect(screen.getByText('Percentage: 100.0%')).toBeDefined()
    expectNoNonFiniteText()
  })
})
