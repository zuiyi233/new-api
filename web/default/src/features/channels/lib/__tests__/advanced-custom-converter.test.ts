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
// LOCAL-ADAPT: upstream bea361647 — 高级自定义路由新增
// openai_responses_to_claude_messages 转换器（incoming 只允许 /v1/responses，
// 上游默认走 Anthropic Messages）。
import { describe, expect, test } from 'vitest'
import type { AdvancedCustomConfig } from '../../types'
import {
  ADVANCED_CUSTOM_CONVERTER_OPTIONS,
  getAdvancedCustomUpstreamPathPlaceholder,
  getDefaultAdvancedCustomIncomingPath,
  isAdvancedCustomIncomingPathAllowed,
  validateAdvancedCustomConfig,
} from '../advanced-custom'

const converter = 'openai_responses_to_claude_messages'

describe('advanced custom OpenAI Responses to Anthropic Messages converter', () => {
  test('is offered as a converter option', () => {
    expect(
      ADVANCED_CUSTOM_CONVERTER_OPTIONS.map((option) => option.value)
    ).toContain(converter)
  })

  test('is allowed on the Responses path only', () => {
    expect(
      isAdvancedCustomIncomingPathAllowed('/v1/responses', converter)
    ).toBe(true)
    for (const path of [
      '/v1/messages',
      '/v1/chat/completions',
      '/v1/completions',
    ]) {
      expect(isAdvancedCustomIncomingPathAllowed(path, converter)).toBe(false)
    }
    expect(getDefaultAdvancedCustomIncomingPath(converter)).toBe(
      '/v1/responses'
    )
  })

  test('suggests the Anthropic Messages upstream path', () => {
    expect(getAdvancedCustomUpstreamPathPlaceholder(converter)).toBe(
      '/v1/messages'
    )
  })

  test('validates a Responses to Anthropic Messages route', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [
        {
          incoming_path: '/v1/responses',
          upstream_path: '/v1/messages',
          converter,
          auth: { type: 'header', name: 'x-api-key', value: '{api_key}' },
        },
      ],
    }

    expect(validateAdvancedCustomConfig(config)).toBeNull()
  })

  test('rejects the converter on another incoming path', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [
        {
          incoming_path: '/v1/chat/completions',
          upstream_path: '/v1/messages',
          converter,
        },
      ],
    }

    expect(validateAdvancedCustomConfig(config)?.message).toBe(
      'Converter does not match incoming path'
    )
  })
})
