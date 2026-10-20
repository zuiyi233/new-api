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
import { categorizeModels, getModelCategory } from '../model-categories.ts'

describe('getModelCategory OpenAI TTS anchoring', () => {
  test('tts-1 is OpenAI', () => {
    assert.equal(getModelCategory('tts-1'), 'OpenAI')
  })

  test('tts-1-hd is OpenAI', () => {
    assert.equal(getModelCategory('tts-1-hd'), 'OpenAI')
  })

  test('provider/tts-1 is OpenAI (slash delimiter)', () => {
    assert.equal(getModelCategory('provider/tts-1'), 'OpenAI')
  })

  test('provider.tts-1 is OpenAI (dot delimiter)', () => {
    assert.equal(getModelCategory('provider.tts-1'), 'OpenAI')
  })

  test('qwen-tts-1 is Qwen, not OpenAI', () => {
    assert.equal(getModelCategory('qwen-tts-1'), 'Qwen')
  })

  test('qwen-tts is Qwen, not OpenAI', () => {
    assert.equal(getModelCategory('qwen-tts'), 'Qwen')
  })

  test('ordinary-model-tts-1 is not OpenAI', () => {
    assert.notEqual(getModelCategory('ordinary-model-tts-1'), 'OpenAI')
  })

  test('case-insensitive matching (TTS-1-HD)', () => {
    assert.equal(getModelCategory('TTS-1-HD'), 'OpenAI')
  })

  test('whitespace is trimmed before classification', () => {
    assert.equal(getModelCategory('  tts-1  '), 'OpenAI')
  })
})

describe('getModelCategory existing provider regressions', () => {
  test('gpt-4o is OpenAI', () => {
    assert.equal(getModelCategory('gpt-4o'), 'OpenAI')
  })

  test('o1 is OpenAI (anchor at start)', () => {
    assert.equal(getModelCategory('o1'), 'OpenAI')
  })

  test('o3-mini is OpenAI', () => {
    assert.equal(getModelCategory('o3-mini'), 'OpenAI')
  })

  test('claude-3-5-sonnet is Anthropic', () => {
    assert.equal(getModelCategory('claude-3-5-sonnet-20241022'), 'Anthropic')
  })

  test('anthropic/claude variant stays Anthropic', () => {
    assert.equal(getModelCategory('anthropic/claude-3-haiku'), 'Anthropic')
  })

  test('gemini-2.0-flash is Gemini', () => {
    assert.equal(getModelCategory('gemini-2.0-flash'), 'Gemini')
  })

  test('gemma is Gemini', () => {
    assert.equal(getModelCategory('gemma-2'), 'Gemini')
  })

  test('qwen2.5-72b-instruct is Qwen', () => {
    assert.equal(getModelCategory('qwen2.5-72b-instruct'), 'Qwen')
  })

  test('deepseek-chat is DeepSeek', () => {
    assert.equal(getModelCategory('deepseek-chat'), 'DeepSeek')
  })
})

describe('categorizeModels grouping', () => {
  test('groups mixed models by category', () => {
    const result = categorizeModels([
      'tts-1',
      'qwen-tts-1',
      'claude-3-haiku',
      'gemini-flash',
    ])

    assert.deepEqual(result, {
      OpenAI: ['tts-1'],
      Qwen: ['qwen-tts-1'],
      Anthropic: ['claude-3-haiku'],
      Gemini: ['gemini-flash'],
    })
  })
})

// LOCAL-ADAPT: upstream f92c57650 — Cloudflare clef + NVIDIA model families.
describe('getModelCategory Cloudflare and NVIDIA families', () => {
  test('clef is Cloudflare', () => {
    assert.equal(getModelCategory('clef'), 'Cloudflare')
  })

  test('@hf/clef-streaming is Cloudflare', () => {
    assert.equal(getModelCategory('@hf/clef-streaming'), 'Cloudflare')
  })

  test('nv-embed-qa-4 is NVIDIA', () => {
    assert.equal(getModelCategory('nv-embed-qa-4'), 'NVIDIA')
  })

  test('nv-rerank-4b-v3 is NVIDIA', () => {
    assert.equal(getModelCategory('nv-rerank-4b-v3'), 'NVIDIA')
  })

  test('riva-translate is NVIDIA', () => {
    assert.equal(getModelCategory('riva-translate'), 'NVIDIA')
  })

  test('parakeet-tdt-0.6b-v2 is NVIDIA', () => {
    assert.equal(getModelCategory('parakeet-tdt-0.6b-v2'), 'NVIDIA')
  })

  test('canary-1b-flash is NVIDIA', () => {
    assert.equal(getModelCategory('canary-1b-flash'), 'NVIDIA')
  })

  test('nemoretriever-embed-mis-v1.5 is NVIDIA', () => {
    assert.equal(getModelCategory('nemoretriever-embed-mis-v1.5'), 'NVIDIA')
  })
})
