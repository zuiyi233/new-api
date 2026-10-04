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
import type { AdvancedCustomConfig, AdvancedCustomRoute } from '../../types'
import {
  ADVANCED_CUSTOM_MODEL_LIST_PATH,
  hasValidAdvancedCustomModelListRoute,
  validateAdvancedCustomConfig,
} from '../advanced-custom.ts'

const modelListRoute: AdvancedCustomRoute = {
  incoming_path: ADVANCED_CUSTOM_MODEL_LIST_PATH,
  upstream_path: ADVANCED_CUSTOM_MODEL_LIST_PATH,
  converter: 'none',
}

describe('validateAdvancedCustomConfig OpenAI Models route', () => {
  test('accepts a single well-formed OpenAI Models route', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [modelListRoute],
    }
    assert.equal(validateAdvancedCustomConfig(config), null)
  })

  test('rejects a second OpenAI Models route', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [modelListRoute, { ...modelListRoute }],
    }
    assert.equal(
      validateAdvancedCustomConfig(config)?.message,
      'Only one OpenAI Models route is allowed'
    )
  })

  test('rejects client model rules on the OpenAI Models route', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [
        { ...modelListRoute, models: ['gpt-4o', 'gpt-4o-mini'] },
      ],
    }
    assert.equal(
      validateAdvancedCustomConfig(config)?.message,
      'OpenAI Models route does not support client model rules'
    )
  })

  test('rejects a converter on the OpenAI Models route', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [
        {
          incoming_path: ADVANCED_CUSTOM_MODEL_LIST_PATH,
          upstream_path: '/v1/models',
          converter: 'openai_chat_completions_to_anthropic_messages',
        },
      ],
    }
    assert.equal(
      validateAdvancedCustomConfig(config)?.message,
      'OpenAI Models route must use native forwarding'
    )
  })

  test('rejects {model} in the OpenAI Models upstream path', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [
        {
          incoming_path: ADVANCED_CUSTOM_MODEL_LIST_PATH,
          upstream_path: '/v1/models/{model}',
          converter: 'none',
        },
      ],
    }
    assert.equal(
      validateAdvancedCustomConfig(config)?.message,
      'OpenAI Models upstream path must not contain {model}'
    )
  })
})

describe('hasValidAdvancedCustomModelListRoute', () => {
  test('true when the config contains a valid OpenAI Models route', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [modelListRoute],
    }
    assert.equal(hasValidAdvancedCustomModelListRoute(config), true)
  })

  test('false when the OpenAI Models route is invalid', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [
        { ...modelListRoute, upstream_path: '/v1/models/{model}' },
      ],
    }
    assert.equal(hasValidAdvancedCustomModelListRoute(config), false)
  })

  test('false without an OpenAI Models route', () => {
    const config: AdvancedCustomConfig = {
      advanced_routes: [
        {
          incoming_path: '/v1/chat/completions',
          upstream_path: '/v1/chat/completions',
          converter: 'none',
        },
      ],
    }
    assert.equal(hasValidAdvancedCustomModelListRoute(config), false)
  })

  test('false for null config', () => {
    assert.equal(hasValidAdvancedCustomModelListRoute(null), false)
  })
})
