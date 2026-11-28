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
import { describe, expect, test } from 'vitest'
import {
  deriveInstallState,
  marketplaceSourceKind,
  parseMarketplaceIndex,
  resolvePluginSourceUrl,
} from '../marketplace'
import { parsePluginChangelog } from '../plugin-changelog'
import { parsePluginMetaPreview } from '../plugin-meta-preview'
import { pluginScopeNeedsReview } from '../plugin-scope'
import {
  fromRequestPluginConfigDraft,
  requestPluginFieldKind,
  toRequestPluginConfigDraft,
} from '../request-plugins'

const META_SOURCE = `export const MODELS = ['video-a', 'video-b']
export const meta = {
  apiVersion: 1,
  key: 'acme_video',
  name: 'ACME Video',
  version: '1.2.0',
  author: { name: 'ACME' },
  models: MODELS,
  fetchMode: 'per_task',
  baseUrl: 'https://api.acme.test',
  channelTypes: [55],
  allowedHosts: ['cdn.acme.test'],
  auth: { type: 'api_key' },
  protocols: ['openai_video'],
  routes: [{ method: 'POST', path: '/videos', type: 'submit' }],
}
export function buildSubmitRequest() { return {} }
`

describe('parsePluginMetaPreview', () => {
  test('reads the declared fields of a static meta literal', () => {
    const preview = parsePluginMetaPreview(META_SOURCE)
    expect(preview.status).toBe('parsed')
    expect(preview.fields.models).toEqual({
      state: 'value',
      value: ['video-a', 'video-b'],
      origin: 'source',
    })
    expect(preview.fields.channelTypes.state).toBe('value')
    expect(preview.fields.baseUrl).toEqual({
      state: 'value',
      value: 'https://api.acme.test',
      origin: 'source',
    })
    expect(preview.fields.auth.state).toBe('value')
    if (preview.fields.auth.state === 'value') {
      expect(preview.fields.auth.value).toBe('api_key')
    }
    expect(preview.fields.routes.state).toBe('value')
  })

  test('marks a field the literal does not declare as missing', () => {
    const preview = parsePluginMetaPreview(
      `export const meta = { apiVersion: 1, key: 'a', name: 'A', models: ['m'] }`
    )
    expect(preview.fields.models.state).toBe('value')
    expect(preview.fields.allowedHosts).toEqual({
      state: 'missing',
      origin: 'source',
    })
  })

  test('refuses to preview a dynamic declaration', () => {
    const spread = parsePluginMetaPreview(
      `const base = {}
       export const meta = { ...base, key: 'a' }`
    )
    expect(spread.status).toBe('unavailable')

    const called = parsePluginMetaPreview(`export const meta = buildMeta()`)
    expect(called.status).toBe('unavailable')

    const mutated = parsePluginMetaPreview(
      `export const meta = { key: 'a', models: [] }
       meta.models.push('b')`
    )
    expect(mutated.status).toBe('unavailable')
  })
})

describe('marketplace sources and index', () => {
  test('decides a source kind by its address, as the gateway does', () => {
    expect(
      marketplaceSourceKind('https://www.newapi.ai/api/v1/plugins/index.json')
    ).toBe('official')
    expect(
      marketplaceSourceKind(
        'https://raw.githubusercontent.com/QuantumNous/new-api-plugins/main/index.json'
      )
    ).toBe('official')
    expect(
      marketplaceSourceKind('https://www.newapi.ai/api/v1/community/index.json')
    ).toBe('community')
    expect(
      marketplaceSourceKind('https://plugins.example.test/index.json')
    ).toBe('third_party')
  })

  test('parses community fields, drops dynamic icons and revoked files', () => {
    const index = parseMarketplaceIndex({
      indexVersion: 1,
      name: 'Community',
      plugins: [
        {
          key: 'alice_video',
          name: 'Alice Video',
          latest: '1.1.0',
          author: { login: 'alice', url: 'https://github.com/alice' },
          installs30d: 42,
          recommended: true,
          icon: 'data:image/svg+xml;base64,AAAA',
          models: ['m'],
          versions: [
            {
              version: '1.1.0',
              path: 'alice_video/1.1.0/plugin.js',
              sha256: 'aa',
            },
            { version: '0.9.0', path: 'old/plugin.js', kind: 'provider' },
          ],
        },
      ],
      revoked: [{ sha256: 'BB', key: 'alice_video', reason: { en: 'bad' } }],
    })
    expect(index.plugins).toHaveLength(1)
    const plugin = index.plugins[0]
    expect(plugin.installs30d).toBe(42)
    expect(plugin.recommended).toBe(true)
    expect(plugin.author?.login).toBe('alice')
    expect(plugin.icon).toBeUndefined()
    expect(plugin.versions.map((version) => version.version)).toEqual(['1.1.0'])
    expect(index.revoked?.[0].sha256).toBe('BB')
  })

  test('keeps a source path on the origin that served the index', () => {
    const base = 'https://raw.githubusercontent.com/o/r/main/index.json'
    expect(resolvePluginSourceUrl(base, 'p/1.0.0/plugin.js')).toBe(
      'https://raw.githubusercontent.com/o/r/main/p/1.0.0/plugin.js'
    )
    expect(
      resolvePluginSourceUrl(base, 'https://elsewhere.test/plugin.js')
    ).toBe(null)
    expect(resolvePluginSourceUrl(base, 'javascript:alert(1)')).toBe(null)
  })

  test('separates an upgrade from a version the index does not list', () => {
    const plugin = {
      key: 'alice_video',
      name: 'Alice Video',
      latest: '1.2.0',
      versions: [
        { version: '1.1.0', path: 'a/1.1.0/plugin.js' },
        { version: '1.2.0', path: 'a/1.2.0/plugin.js' },
      ],
    }
    const installedAt = (version: string) =>
      ({
        meta: {
          apiVersion: 1,
          key: 'alice_video',
          name: 'Alice Video',
          version,
          author: { name: 'alice' },
          models: [],
          fetchMode: 'per_task',
        },
        source: 'override',
        enabled: true,
        active: true,
        source_hash: '',
        remark: '',
        runtime_status: 'registered',
        channel_count: 0,
        in_flight_count: 0,
      }) as never
    expect(deriveInstallState(plugin, []).status).toBe('not_installed')
    expect(deriveInstallState(plugin, [installedAt('1.1.0')])).toEqual({
      status: 'upgradable',
      installedVersion: '1.1.0',
      latestVersion: '1.2.0',
    })
    expect(deriveInstallState(plugin, [installedAt('0.8.0')])).toEqual({
      status: 'diverged',
      installedVersion: '0.8.0',
      latestVersion: '1.2.0',
    })
  })
})

describe('parsePluginChangelog', () => {
  const identity = { plugin: 'alice_video', version: '1.2.0', locale: 'en' }
  const valid = `---
changelogVersion: 1
plugin: alice_video
version: 1.2.0
locale: en
translations:
  zh-CN: CHANGELOG.zh-CN.md
---

# Changelog

## [1.2.0]

### Added

- A **faster** submit path, with \`retry\`.

### Fixed

- Reads the poll interval from the response.

### Migration

- Nothing to do.
`

  test('reads sections and the translation table', () => {
    const parsed = parsePluginChangelog(valid, identity, 'https://x.test/c.md')
    expect(parsed.document.sections.map((section) => section.category)).toEqual(
      ['Added', 'Fixed', 'Migration']
    )
    expect(parsed.translations).toEqual({ 'zh-CN': 'CHANGELOG.zh-CN.md' })
  })

  test('rejects a mismatched identity and unordered categories', () => {
    expect(() =>
      parsePluginChangelog(
        valid,
        { ...identity, version: '1.3.0' },
        'https://x.test/c.md'
      )
    ).toThrow()
    const unordered = valid
      .replace('### Added', '### TEMP')
      .replace('### Fixed', '### Added')
      .replace('### TEMP', '### Fixed')
    expect(() =>
      parsePluginChangelog(unordered, identity, 'https://x.test/c.md')
    ).toThrow()
  })

  test('rejects markup an entry must not carry', () => {
    expect(() =>
      parsePluginChangelog(
        valid.replace('- Reads the poll interval', '- ![x](y) Reads the poll'),
        identity,
        'https://x.test/c.md'
      )
    ).toThrow()
    expect(() =>
      parsePluginChangelog(
        valid.replace(
          '- Reads the poll interval from the response.',
          '- Reads the poll interval\n  - nested'
        ),
        identity,
        'https://x.test/c.md'
      )
    ).toThrow()
  })
})

describe('pluginScopeNeedsReview', () => {
  const instance = {
    id: 'rp_1',
    name: 'A',
    plugin: 'p',
    enabled: true,
    global: false,
    groups: [],
    models: [],
    config: {},
    plugin_scope: { models: ['m1'], channel_types: [1] },
  }

  test('asks for review when the plugin widened where it runs', () => {
    expect(
      pluginScopeNeedsReview(instance, {
        scope: { models: ['m1', 'm2'], channel_types: [1] },
      })
    ).toBe(true)
    expect(
      pluginScopeNeedsReview(instance, {
        scope: { models: ['m1'], channel_types: [1] },
      })
    ).toBe(false)
  })

  test('asks for review when the plugin no longer declares a scope', () => {
    expect(pluginScopeNeedsReview(instance, { scope: null })).toBe(true)
    expect(pluginScopeNeedsReview(instance, undefined)).toBe(false)
  })
})

describe('request plugin config draft', () => {
  const schema = {
    type: 'object' as const,
    properties: {
      enabled: { type: 'boolean' as const, title: 'Enabled', default: true },
      mode: {
        type: 'string' as const,
        title: 'Mode',
        enum: ['a', 'b'],
        default: 'a',
      },
      limit: {
        type: 'integer' as const,
        title: 'Limit',
        minimum: 1,
        maximum: 10,
      },
      lines: {
        type: 'array' as const,
        title: 'Lines',
        items: { type: 'string' as const, title: 'Line' },
      },
      size: {
        type: 'number' as const,
        title: 'Size',
        unit: 'byte' as const,
        maximum: 1_000_000,
      },
      advanced: {
        type: 'string' as const,
        title: 'Advanced',
        visibleWhen: { mode: ['b'] },
      },
    },
  }

  test('maps schema shapes to the editor control of each field', () => {
    expect(requestPluginFieldKind(schema.properties.enabled)).toBe('boolean')
    expect(requestPluginFieldKind(schema.properties.mode)).toBe('enum')
    expect(requestPluginFieldKind(schema.properties.lines)).toBe('lines')
    expect(requestPluginFieldKind(schema.properties.size)).toBe('bytes')
  })

  test('round-trips typed values and keeps a hidden field', () => {
    const draft = toRequestPluginConfigDraft(schema, {
      enabled: false,
      mode: 'b',
      limit: 3,
      lines: ['x', 'y'],
      size: 2000,
      advanced: 'kept',
    })
    expect(draft.lines).toBe('x\ny')
    expect(draft.size).toEqual({ amount: '2', scale: 1000 })

    const parsed = fromRequestPluginConfigDraft(schema, draft)
    expect(parsed.errors).toEqual({})
    expect(parsed.config).toEqual({
      enabled: false,
      mode: 'b',
      limit: 3,
      lines: ['x', 'y'],
      size: 2000,
      advanced: 'kept',
    })

    const hidden = fromRequestPluginConfigDraft(schema, {
      ...draft,
      mode: 'a',
    })
    expect(hidden.errors).toEqual({})
    expect(hidden.config.advanced).toBe('kept')
  })

  test('reports a value outside its declared bound', () => {
    const parsed = fromRequestPluginConfigDraft(schema, {
      enabled: true,
      mode: 'a',
      limit: '20',
      lines: '',
      size: { amount: '3', scale: 1000 * 1000 },
    })
    expect(parsed.errors.limit?.message).toContain('{{value}}')
    expect(parsed.errors.size?.message).toContain('{{value}}')
    expect(parsed.config.limit).toBeUndefined()
    expect(parsed.config.size).toBeUndefined()
  })
})
