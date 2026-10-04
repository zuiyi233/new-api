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
import type { ModelSettings } from '../../../system-settings/types.ts'
import {
  EMPTY_PRICING_CONFIG,
  PRICING_MAP_KEYS,
  applyPricingOptionUpdates,
  computePricingOptionUpdates,
  hasPricingConfig,
  parsePricingMaps,
  readPricingConfig,
  rebuildPricingMaps,
  shouldRewritePricing,
  type PricingFields,
  type PricingMaps,
} from '../pricing-config.ts'

const EMPTY_FIELDS: PricingFields = {
  price: '',
  ratio: '',
  cacheRatio: '',
  completionRatio: '',
  imageRatio: '',
  audioRatio: '',
  audioCompletionRatio: '',
}

function settingsWithMaps(
  maps: Partial<PricingMaps>,
  raw: Record<string, string> = {}
): ModelSettings {
  const serialized: Record<string, string> = {}
  for (const key of PRICING_MAP_KEYS) {
    if (raw[key] !== undefined) {
      serialized[key] = raw[key]
      continue
    }
    const value = maps[key]
    serialized[key] = value === undefined ? '{}' : JSON.stringify(value)
  }
  return serialized as unknown as ModelSettings
}

function pricingMaps(entries: Partial<PricingMaps>): PricingMaps {
  return {
    ModelPrice: entries.ModelPrice ?? {},
    ModelRatio: entries.ModelRatio ?? {},
    CacheRatio: entries.CacheRatio ?? {},
    CompletionRatio: entries.CompletionRatio ?? {},
    ImageRatio: entries.ImageRatio ?? {},
    AudioRatio: entries.AudioRatio ?? {},
    AudioCompletionRatio: entries.AudioCompletionRatio ?? {},
  }
}

function mapsWithName(modelName: string, value: number): PricingMaps {
  return pricingMaps({
    ModelPrice: { [modelName]: value },
    ModelRatio: { [modelName]: value },
    CacheRatio: { [modelName]: value },
    CompletionRatio: { [modelName]: value },
    ImageRatio: { [modelName]: value },
    AudioRatio: { [modelName]: value },
    AudioCompletionRatio: { [modelName]: value },
  })
}

function rebuild(
  options: Partial<{
    maps: PricingMaps
    isEditing: boolean
    oldModelName: string
    finalModelName: string
    loadedPricingName: string
    pricingMode: 'per-token' | 'per-request'
    fields: PricingFields
  }>
): PricingMaps {
  return rebuildPricingMaps({
    maps: options.maps ?? mapsWithName('gpt-4', 1),
    isEditing: options.isEditing ?? false,
    oldModelName: options.oldModelName ?? '',
    finalModelName: options.finalModelName ?? 'gpt-4',
    loadedPricingName: options.loadedPricingName ?? '',
    pricingMode: options.pricingMode ?? 'per-token',
    fields: options.fields ?? EMPTY_FIELDS,
  })
}

function assertSparse(maps: PricingMaps, modelName: string, value: number) {
  for (const key of ['ModelPrice', 'ModelRatio', 'CacheRatio'] as const) {
    assert.deepEqual(maps[key], { [modelName]: value })
  }
}

describe('readPricingConfig', () => {
  test('returns the empty config for null settings', () => {
    assert.equal(readPricingConfig(null, 'gpt-4'), EMPTY_PRICING_CONFIG)
  })

  test('returns the empty config for an empty model name', () => {
    assert.equal(
      readPricingConfig(settingsWithMaps({}), ''),
      EMPTY_PRICING_CONFIG
    )
  })

  test('returns empty per-token config when the name has no pricing', () => {
    const config = readPricingConfig(settingsWithMaps({}), 'unpriced')
    assert.deepEqual(config, EMPTY_PRICING_CONFIG)
  })

  test('a 0 ratio is configured and prefilled as "0" (per-token)', () => {
    const config = readPricingConfig(
      settingsWithMaps({ ModelRatio: { 'gpt-4': 0 } }),
      'gpt-4'
    )
    assert.equal(config.mode, 'per-token')
    assert.equal(config.fields.ratio, '0')
    assert.equal(config.promptPrice, '0')
    assert.equal(config.advancedOpen, false)
  })

  test('a 0 cache ratio is configured: shown and advanced section open', () => {
    const config = readPricingConfig(
      settingsWithMaps({ CacheRatio: { 'gpt-4': 0 } }),
      'gpt-4'
    )
    assert.equal(config.fields.cacheRatio, '0')
    assert.equal(config.advancedOpen, true)
  })

  test('ratios 0 in advanced maps stay visible instead of collapsing', () => {
    const config = readPricingConfig(
      settingsWithMaps({
        CacheRatio: { 'gpt-4': 0 },
        ImageRatio: { 'gpt-4': 0 },
        AudioRatio: { 'gpt-4': 0 },
        AudioCompletionRatio: { 'gpt-4': 0 },
      }),
      'gpt-4'
    )
    assert.equal(config.advancedOpen, true)
    assert.equal(config.fields.cacheRatio, '0')
    assert.equal(config.fields.imageRatio, '0')
    assert.equal(config.fields.audioRatio, '0')
    assert.equal(config.fields.audioCompletionRatio, '0')
  })

  test('a per-request price wins outright (even 0) and clears ratios', () => {
    const config = readPricingConfig(
      settingsWithMaps({
        ModelPrice: { 'gpt-4': 0 },
        ModelRatio: { 'gpt-4': 3 },
        CacheRatio: { 'gpt-4': 0.1 },
      }),
      'gpt-4'
    )
    assert.equal(config.mode, 'per-request')
    assert.equal(config.fields.price, '0')
    assert.equal(config.fields.ratio, '')
    assert.equal(config.fields.cacheRatio, '')
    assert.equal(config.promptPrice, '')
    assert.equal(config.advancedOpen, false)
  })

  test('per-token prefill derives prompt/completion prices from ratios', () => {
    const config = readPricingConfig(
      settingsWithMaps({
        ModelRatio: { 'gpt-4': 2 },
        CompletionRatio: { 'gpt-4': 3 },
      }),
      'gpt-4'
    )
    assert.equal(config.fields.ratio, '2')
    assert.equal(config.fields.completionRatio, '3')
    assert.equal(config.promptPrice, '4')
    assert.equal(config.completionPrice, '12')
  })
})

describe('hasPricingConfig', () => {
  test('empty fields are not config', () => {
    assert.equal(hasPricingConfig('per-token', EMPTY_FIELDS), false)
    assert.equal(hasPricingConfig('per-request', EMPTY_FIELDS), false)
  })

  test('"0" is explicit configuration, empty string is not', () => {
    assert.equal(hasPricingConfig('per-token', { ratio: '0' }), true)
    assert.equal(hasPricingConfig('per-token', { ratio: '' }), false)
    assert.equal(hasPricingConfig('per-request', { price: '0' }), true)
    assert.equal(hasPricingConfig('per-request', { price: '' }), false)
  })

  test('any advanced ratio counts as configuration', () => {
    assert.equal(hasPricingConfig('per-token', { cacheRatio: '0.1' }), true)
    assert.equal(
      hasPricingConfig('per-token', { audioCompletionRatio: '1' }),
      true
    )
  })
})

describe('shouldRewritePricing', () => {
  test('only rewrites the loaded name or a name the user priced', () => {
    assert.equal(
      shouldRewritePricing({
        hasConfig: false,
        finalModelName: 'other',
        loadedPricingName: '',
      }),
      false
    )
    assert.equal(
      shouldRewritePricing({
        hasConfig: false,
        finalModelName: 'gpt-4',
        loadedPricingName: 'gpt-4',
      }),
      true
    )
    assert.equal(
      shouldRewritePricing({
        hasConfig: true,
        finalModelName: 'gpt-4',
        loadedPricingName: '',
      }),
      true
    )
  })
})

describe('rebuildPricingMaps', () => {
  test('toolbar create over an existing name with no pricing keeps that pricing', () => {
    const next = rebuild({
      maps: mapsWithName('gpt-4', 2),
      loadedPricingName: '',
      finalModelName: 'gpt-4',
      fields: EMPTY_FIELDS,
    })
    assertSparse(next, 'gpt-4', 2)
  })

  test('missing-model prefill (loaded name) clears pricing when all fields cleared', () => {
    const next = rebuild({
      maps: mapsWithName('gpt-4', 2),
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-4',
      fields: EMPTY_FIELDS,
    })
    for (const key of ['ModelPrice', 'ModelRatio', 'CacheRatio'] as const) {
      assert.deepEqual(next[key], {})
    }
  })

  test('editing a model and clearing pricing removes its entries', () => {
    const next = rebuild({
      maps: mapsWithName('gpt-4', 2),
      isEditing: true,
      oldModelName: 'gpt-4',
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-4',
      fields: EMPTY_FIELDS,
    })
    for (const key of ['ModelRatio', 'CompletionRatio'] as const) {
      assert.deepEqual(next[key], {})
    }
  })

  test('editing a model and clearing pricing leaves other names untouched', () => {
    const maps = mapsWithName('gpt-4', 2)
    maps.ModelRatio['claude-3'] = 5
    const next = rebuild({
      maps,
      isEditing: true,
      oldModelName: 'gpt-4',
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-4',
      fields: EMPTY_FIELDS,
    })
    assert.deepEqual(next.ModelRatio, { 'claude-3': 5 })
  })

  test('rename onto an existing name never touches the target pricing', () => {
    const maps = mapsWithName('gpt-4', 2)
    maps.ModelRatio['gpt-5'] = 9
    const next = rebuild({
      maps,
      isEditing: true,
      oldModelName: 'gpt-4',
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-5',
      fields: EMPTY_FIELDS,
    })
    assert.deepEqual(next.ModelRatio, { 'gpt-5': 9 })
    assert.deepEqual(next.CacheRatio, {})
  })

  test('rename with explicit pricing rebuilds the new name only', () => {
    const maps = mapsWithName('gpt-4', 2)
    maps.ModelRatio['gpt-5'] = 9
    const next = rebuild({
      maps,
      isEditing: true,
      oldModelName: 'gpt-4',
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-5',
      fields: { ratio: '3' },
    })
    assert.deepEqual(next.ModelRatio, { 'gpt-5': 3 })
    assert.deepEqual(next.CacheRatio, {})
  })

  test('explicitly priced name wins outright: stale entries across maps are replaced', () => {
    const next = rebuild({
      maps: mapsWithName('gpt-4', 2),
      loadedPricingName: '',
      finalModelName: 'gpt-4',
      fields: { ratio: '1.5' },
    })
    assert.deepEqual(next.ModelRatio, { 'gpt-4': 1.5 })
    assert.deepEqual(next.ModelPrice, {})
    assert.deepEqual(next.CacheRatio, {})
  })

  test('user-entered 0 is preserved, empty strings are not written', () => {
    const next = rebuild({
      maps: mapsWithName('gpt-4', 2),
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-4',
      fields: { ratio: '0', cacheRatio: '' },
    })
    assert.deepEqual(next.ModelRatio, { 'gpt-4': 0 })
    assert.deepEqual(next.CacheRatio, {})
  })

  test('per-request price mode replaces ratio entries with the price', () => {
    const next = rebuild({
      maps: mapsWithName('gpt-4', 2),
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-4',
      pricingMode: 'per-request',
      fields: { price: '0.01' },
    })
    assert.deepEqual(next.ModelPrice, { 'gpt-4': 0.01 })
    assert.deepEqual(next.ModelRatio, {})
  })

  test('the input maps are not mutated', () => {
    const maps = mapsWithName('gpt-4', 2)
    const snapshot = JSON.stringify(maps)
    rebuild({ maps, loadedPricingName: '', finalModelName: 'gpt-4' })
    assert.equal(JSON.stringify(maps), snapshot)
  })
})

describe('parsePricingMaps and computePricingOptionUpdates', () => {
  test('parsePricingMaps reads all seven maps, tolerant of bad JSON', () => {
    const maps = parsePricingMaps(
      settingsWithMaps(
        { ModelRatio: { 'gpt-4': 2 } },
        { CacheRatio: 'not json' }
      )
    )
    assert.deepEqual(maps.ModelRatio, { 'gpt-4': 2 })
    assert.deepEqual(maps.CacheRatio, {})
    assert.ok(maps.ModelPrice)
    assert.ok(maps.CompletionRatio)
    assert.ok(maps.ImageRatio)
    assert.ok(maps.AudioRatio)
    assert.ok(maps.AudioCompletionRatio)
  })

  test('only changed options are emitted, in canonical order', () => {
    const settings = settingsWithMaps({
      ModelRatio: { 'gpt-4': 2 },
      CacheRatio: { 'gpt-4': 0.1 },
    })
    const next = rebuild({
      maps: parsePricingMaps(settings),
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-4',
      fields: EMPTY_FIELDS,
    })
    const updates = computePricingOptionUpdates(settings, next)
    assert.deepEqual(
      updates.map((u) => u.key),
      ['ModelRatio', 'CacheRatio']
    )
    assert.equal(updates[0].value, '{}')
    assert.equal(updates[1].value, '{}')
  })

  test('unchanged maps produce no option updates', () => {
    const settings = settingsWithMaps({
      ModelRatio: { 'gpt-4': 2 },
    })
    const next = rebuild({
      maps: parsePricingMaps(settings),
      loadedPricingName: 'gpt-4',
      finalModelName: 'gpt-4',
      fields: { ratio: '2' },
    })
    assert.deepEqual(computePricingOptionUpdates(settings, next), [])
  })
})

describe('applyPricingOptionUpdates', () => {
  test('all options succeed: empty failure list, every update applied', async () => {
    const applied: string[] = []
    const failedKeys = await applyPricingOptionUpdates(
      async (update) => {
        applied.push(update.key)
      },
      [
        { key: 'ModelRatio', value: '{}' },
        { key: 'CacheRatio', value: '{}' },
      ]
    )
    assert.deepEqual(failedKeys, [])
    assert.deepEqual(applied, ['ModelRatio', 'CacheRatio'])
  })

  test('a failing option does not abort the remaining updates', async () => {
    const applied: string[] = []
    const failedKeys = await applyPricingOptionUpdates(
      async (update) => {
        if (update.key === 'ModelRatio') {
          throw new Error('boom')
        }
        applied.push(update.key)
      },
      [
        { key: 'ModelRatio', value: '{}' },
        { key: 'CacheRatio', value: '{}' },
      ]
    )
    assert.deepEqual(failedKeys, ['ModelRatio'])
    assert.deepEqual(applied, ['CacheRatio'])
  })

  test('failing first and last entries are both reported, order preserved', async () => {
    const failedKeys = await applyPricingOptionUpdates(
      async (update) => {
        if (update.key === 'ModelRatio' || update.key === 'ImageRatio') {
          throw new Error('boom')
        }
      },
      [
        { key: 'ModelRatio', value: '{}' },
        { key: 'CompletionRatio', value: '{}' },
        { key: 'ImageRatio', value: '{}' },
      ]
    )
    assert.deepEqual(failedKeys, ['ModelRatio', 'ImageRatio'])
  })

  test('every option failing reports every key', async () => {
    const failedKeys = await applyPricingOptionUpdates(async () => {
      throw new Error('boom')
    }, [
      { key: 'ModelPrice', value: '{}' },
      { key: 'AudioCompletionRatio', value: '{}' },
    ])
    assert.deepEqual(failedKeys, ['ModelPrice', 'AudioCompletionRatio'])
  })
})
