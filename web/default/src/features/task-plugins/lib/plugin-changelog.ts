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
import { toIntlLocale } from '@/i18n/languages'
import type { MarketplacePlugin } from '../types'
import {
  DEFAULT_MARKETPLACE_INDEX_URL,
  GITHUB_MARKETPLACE_INDEX_URL,
  findMarketplaceVersion,
  resolvePluginSourceUrl,
} from './marketplace'

export const CHANGELOG_CATEGORIES = [
  'Added',
  'Changed',
  'Deprecated',
  'Removed',
  'Fixed',
  'Security',
  'Migration',
] as const
export type ChangelogCategory = (typeof CHANGELOG_CATEGORIES)[number]
export type PluginChangelog = {
  plugin: string
  version: string
  locale: string
  sourceUrl: string
  sections: { category: ChangelogCategory; markdown: string }[]
}

type ChangelogIdentity = { plugin: string; version: string; locale: string }
const MAX_CHANGELOG_BYTES = 256 * 1024

const METADATA_KEYS = new Set([
  'changelogVersion',
  'plugin',
  'version',
  'locale',
  'translations',
])

/** Translate the app's language aliases to canonical release-note language tags. */
export function changelogLocale(language: string): string {
  const normalized = language.trim().replaceAll('_', '-').toLowerCase()
  if (['zh', 'zhcn', 'zh-cn', 'zh-hans'].includes(normalized)) return 'zh-CN'
  if (['zhtw', 'zh-tw', 'zh-hant'].includes(normalized)) return 'zh-TW'
  return toIntlLocale(normalized) ?? 'en'
}

/** A quoted or bare YAML scalar of the changelog header. */
function parseScalar(value: string): string {
  const trimmed = value.trim()
  if (trimmed.length >= 2) {
    const quote = trimmed[0]
    if (
      (quote === '"' || quote === "'") &&
      trimmed.at(-1) === quote &&
      !trimmed.slice(1, -1).includes(quote)
    ) {
      return trimmed.slice(1, -1)
    }
  }
  if (/^[\w.@/-]+$/.test(trimmed)) return trimmed
  throw new Error('Invalid changelog metadata')
}

/**
 * The changelog front matter is a fixed, flat header plus one nested map of
 * translations. It is parsed by this narrow reader rather than a YAML library,
 * so anything beyond those keys is rejected instead of silently interpreted.
 */
function parseChangelogMetadata(lines: string[]): Record<string, unknown> {
  const metadata: Record<string, unknown> = {}
  const translations: Record<string, string> = {}
  let inTranslations = false
  for (const line of lines) {
    if (!line.trim()) continue
    const nested = /^\s{2,}([^\s:]+):\s*(.*)$/.exec(line)
    if (inTranslations && nested) {
      translations[parseScalar(nested[1])] = parseScalar(nested[2])
      continue
    }
    const top = /^([A-Za-z]+):\s*(.*)$/.exec(line)
    if (!top || !METADATA_KEYS.has(top[1])) {
      throw new Error('Invalid changelog metadata')
    }
    if (Object.hasOwn(metadata, top[1])) {
      throw new Error('Invalid changelog metadata')
    }
    inTranslations = false
    if (top[1] === 'translations') {
      if (top[2].trim()) throw new Error('Invalid changelog metadata')
      inTranslations = true
      continue
    }
    if (top[1] === 'changelogVersion') {
      if (top[2].trim() !== '1') throw new Error('Invalid changelog metadata')
      metadata[top[1]] = 1
      continue
    }
    metadata[top[1]] = parseScalar(top[2])
  }
  metadata.translations =
    Object.keys(translations).length > 0 ? translations : undefined
  return metadata
}

function isInlineSafe(text: string): boolean {
  return !/<|!\[|^\s*[-*]\s\[[ xX]\]/.test(text)
}

/**
 * The release body: a level-1 title, one version heading, then one category
 * heading and an unordered list of inline-only entries.
 */
function parseChangelogSections(
  lines: string[],
  version: string
): PluginChangelog['sections'] {
  const body = lines.filter((line) => line.trim().length > 0)
  if (body[0]?.trim() !== '# Changelog') {
    throw new Error('Invalid changelog title')
  }
  if (body[1]?.trim() !== `## [${version}]`) {
    throw new Error('Invalid changelog release heading')
  }
  const sections: PluginChangelog['sections'] = []
  let previousCategory = -1
  let index = 2
  while (index < body.length) {
    const heading = /^### (.+)$/.exec(body[index].trim())
    if (!heading) throw new Error('Invalid changelog category')
    const categoryIndex = (CHANGELOG_CATEGORIES as readonly string[]).indexOf(
      heading[1]
    )
    if (categoryIndex <= previousCategory) {
      throw new Error('Invalid changelog category order')
    }
    previousCategory = categoryIndex
    index += 1
    const entries: string[] = []
    while (index < body.length && !body[index].trim().startsWith('### ')) {
      const line = body[index]
      if (!/^- \S/.test(line) || /^\s/.test(line) || !isInlineSafe(line)) {
        throw new Error('Changelog entries must be nonempty inline paragraphs')
      }
      entries.push(line)
      index += 1
    }
    if (entries.length === 0) {
      throw new Error('Invalid changelog category or list')
    }
    sections.push({
      category: CHANGELOG_CATEGORIES[categoryIndex],
      markdown: entries.join('\n'),
    })
  }
  if (!sections.some((section) => section.category !== 'Migration')) {
    throw new Error('Changelog must contain a change')
  }
  return sections
}

export function parsePluginChangelog(
  text: string,
  identity: ChangelogIdentity,
  sourceUrl: string
): { document: PluginChangelog; translations: Record<string, string> } {
  if (new TextEncoder().encode(text).length > MAX_CHANGELOG_BYTES) {
    throw new Error('Changelog exceeds the size limit')
  }
  const lines = text.replaceAll('\r\n', '\n').split('\n')
  const end = lines.indexOf('---', 1)
  if (lines[0] !== '---' || end < 1) {
    throw new Error('Missing changelog metadata')
  }
  const metadata = parseChangelogMetadata(lines.slice(1, end))
  if (
    metadata.plugin !== identity.plugin ||
    metadata.version !== identity.version ||
    metadata.locale !== identity.locale
  ) {
    throw new Error('Changelog identity does not match the selected version')
  }
  if (
    toIntlLocale(metadata.locale as string) !== metadata.locale ||
    (metadata.locale !== 'en' && metadata.translations !== undefined)
  ) {
    throw new Error('Invalid changelog locale')
  }
  const translations = (metadata.translations ?? {}) as Record<string, string>
  for (const [locale, file] of Object.entries(translations)) {
    if (
      locale === 'en' ||
      toIntlLocale(locale) !== locale ||
      file !== `CHANGELOG.${locale}.md`
    ) {
      throw new Error('Invalid changelog translation filename')
    }
  }
  return {
    document: {
      ...identity,
      sourceUrl,
      sections: parseChangelogSections(lines.slice(end + 1), identity.version),
    },
    translations,
  }
}

/** Resolve the sidecar for an index-registered version, including the official proxy index. */
export function resolvePluginChangelogUrl(
  indexUrl: string,
  plugin: MarketplacePlugin,
  version: string
): string | null {
  const entry = findMarketplaceVersion(plugin, version)
  if (!entry) return null
  const source = resolvePluginSourceUrl(indexUrl, entry.path)
  if (!source) return null
  const url = new URL(source)
  if (url.username || url.password || !url.pathname.endsWith('/plugin.js')) {
    return null
  }
  // The official website rewrites plugin paths into download API URLs. Its
  // release sidecars still live beside the same key/version in the official repo.
  if (indexUrl.trim() === DEFAULT_MARKETPLACE_INDEX_URL) {
    if (
      ![plugin.key, version].every(
        (id) => /^[A-Za-z0-9._-]+$/.test(id) && id !== '.' && id !== '..'
      )
    ) {
      return null
    }
    const expected = new URL(`${plugin.key}/${version}/plugin.js`, indexUrl)
    if (url.pathname !== expected.pathname) return null
    return new URL(
      `plugins/tasks/${plugin.key}/${version}/CHANGELOG.md`,
      GITHUB_MARKETPLACE_INDEX_URL
    ).href
  }
  return new URL('CHANGELOG.md', url).href
}

async function fetchChangelogFile(
  url: string,
  signal: AbortSignal
): Promise<string | null> {
  signal.throwIfAborted()
  const response = await fetch(url, {
    signal,
    credentials: 'omit',
    redirect: 'error',
    referrerPolicy: 'no-referrer',
  })
  if (response.status === 404) {
    await response.body?.cancel()
    return null
  }
  if (!response.ok) {
    await response.body?.cancel()
    throw new Error('Changelog download failed')
  }
  const reader = response.body?.getReader()
  if (!reader) throw new Error('Missing changelog body')
  const decoder = new TextDecoder('utf-8', { fatal: true })
  let bytes = 0
  let text = ''
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      bytes += value.byteLength
      if (bytes > MAX_CHANGELOG_BYTES) {
        throw new Error('Changelog exceeds the size limit')
      }
      text += decoder.decode(value, { stream: true })
    }
    return text + decoder.decode()
  } finally {
    await reader.cancel()
  }
}

export async function fetchPluginChangelog(options: {
  indexUrl: string
  plugin: MarketplacePlugin
  version: string
  language: string
  signal: AbortSignal
}): Promise<PluginChangelog | null> {
  const url = resolvePluginChangelogUrl(
    options.indexUrl,
    options.plugin,
    options.version
  )
  if (!url) throw new Error('No changelog path for the selected version')
  const signal = AbortSignal.any([options.signal, AbortSignal.timeout(15_000)])
  const text = await fetchChangelogFile(url, signal)
  if (text === null) return null
  const identity = {
    plugin: options.plugin.key,
    version: options.version,
    locale: 'en',
  }
  const canonical = parsePluginChangelog(text, identity, url)
  const locale = changelogLocale(options.language)
  const filename = canonical.translations[locale]
  if (filename) {
    try {
      const translatedUrl = new URL(filename, url).href
      const translation = await fetchChangelogFile(translatedUrl, signal)
      if (translation !== null) {
        const translated = parsePluginChangelog(
          translation,
          { ...identity, locale },
          translatedUrl
        )
        if (
          translated.document.sections.length ===
            canonical.document.sections.length &&
          translated.document.sections.every(
            (section, i) =>
              section.category === canonical.document.sections[i].category
          )
        ) {
          return translated.document
        }
      }
    } catch {
      // A missing, invalid or unavailable translation always falls back to English.
      options.signal.throwIfAborted()
    }
  }
  return canonical.document
}
