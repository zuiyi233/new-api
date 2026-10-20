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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
// LOCAL-ADAPT: upstream 6cf0d90b5 — semantics of the upstream
// web/src/features/system-settings/models/__tests__/tool-price-validation.test.tsx.
import i18n from '@/i18n/config'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, test } from 'vitest'
import { ToolPriceSettings } from '../tool-price-settings'

describe('tool price validation', () => {
  beforeAll(async () => {
    await i18n.changeLanguage('en')
  })

  afterEach(() => {
    cleanup()
  })

  test('blocks an empty price without converting it to an explicit zero', () => {
    const queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    })

    render(
      <QueryClientProvider client={queryClient}>
        <ToolPriceSettings defaultValue='{"web_search":10}' />
      </QueryClientProvider>
    )

    const priceInput = screen.getByRole('spinbutton', {
      name: 'Price ($/1K calls): web_search',
    }) as HTMLInputElement
    const saveButton = screen.getByRole('button', {
      name: 'Save tool prices',
    }) as HTMLButtonElement

    fireEvent.change(priceInput, { target: { value: '' } })

    expect(priceInput.getAttribute('aria-invalid')).toBe('true')
    screen.getByText('Please enter a valid number')
    expect(saveButton.disabled).toBe(true)

    fireEvent.change(priceInput, { target: { value: '0' } })

    expect(priceInput.getAttribute('aria-invalid')).toBe('false')
    expect(saveButton.disabled).toBe(false)

    fireEvent.change(priceInput, { target: { value: '0.04' } })

    expect(priceInput.value).toBe('0.04')
    expect(priceInput.validity.valid).toBe(true)
    expect(saveButton.disabled).toBe(false)

    fireEvent.change(priceInput, { target: { value: '0.0001' } })
    expect(priceInput.validity.valid).toBe(true)

    fireEvent.change(priceInput, { target: { value: '0.00001' } })
    expect(priceInput.validity.stepMismatch).toBe(true)

    fireEvent.change(priceInput, { target: { value: '-0.04' } })

    expect(priceInput.getAttribute('aria-invalid')).toBe('true')
    expect(saveButton.disabled).toBe(true)

    queryClient.clear()
  })

  test('shows the DeepSeek Search and Fetch prices for a config saved before they existed', () => {
    const queryClient = new QueryClient()

    render(
      <QueryClientProvider client={queryClient}>
        <ToolPriceSettings defaultValue='{"web_search":10}' />
      </QueryClientProvider>
    )

    for (const key of ['deepseek_search', 'deepseek_fetch']) {
      expect(
        (
          screen.getByRole('spinbutton', {
            name: `Price ($/1K calls): ${key}`,
          }) as HTMLInputElement
        ).value
      ).toBe('0.75')
    }

    queryClient.clear()
  })
})
