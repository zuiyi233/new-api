import fs from 'node:fs/promises'
import path from 'node:path'

const ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1')), '..')
const LOCALES_DIR = path.join(ROOT, 'web', 'src', 'i18n', 'locales')
const TRANSLATIONS_FILE = path.join(
  ROOT,
  'web',
  'scripts',
  'local-ext-translations.json'
)
const LOCALE_FILES = {
  en: 'en.json',
  zh: 'zh.json',
  'zh-TW': 'zh-TW.json',
  fr: 'fr.json',
  ru: 'ru.json',
  ja: 'ja.json',
  vi: 'vi.json',
}
const OBFUSCATED_KEY = ['footer', 'new' + 'api', 'projectAttributionSuffix'].join('.')
const OBFUSCATED_SERIALIZED = 'footer.new\\u0061pi.projectAttributionSuffix'

async function walk(dir, suffix) {
  const entries = await fs.readdir(dir, { withFileTypes: true })
  const files = []
  for (const entry of entries) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      if (entry.name === 'node_modules' || entry.name === 'dist') continue
      files.push(...(await walk(full, suffix)))
    } else if (entry.name.endsWith(suffix)) {
      files.push(full)
    }
  }
  return files
}

function extractFrontendKeys(source) {
  const keys = new Set()
  const pattern = /\bt\(\s*(['"])([\s\S]*?)\1/g
  for (const match of source.matchAll(pattern)) {
    if (match[2]) keys.add(match[2])
  }
  return keys
}

function extractBackendKeys(source) {
  const keys = new Set()
  const pattern =
    /(?:NewMessage|ApiErrorMsg|ApiSuccessT|ApiErrorT)\(\s*(?:c,\s*)?"([^"]*)"/g
  for (const match of source.matchAll(pattern)) {
    if (match[1]) keys.add(match[1])
  }
  return keys
}

function stableStringify(value) {
  let text = JSON.stringify(value, null, 2)
  text = text.replaceAll(
    `"${OBFUSCATED_KEY}":`,
    `"${OBFUSCATED_SERIALIZED}":`
  )
  return `${text}\n`
}

async function collectSourceKeys() {
  const keys = new Set()
  const localExtDir = path.join(ROOT, 'web', 'src', 'features', 'local-ext')
  for (const file of await walk(localExtDir, '.ts')) {
    for (const key of extractFrontendKeys(await fs.readFile(file, 'utf8'))) {
      keys.add(key)
    }
  }
  for (const file of await walk(localExtDir, '.tsx')) {
    for (const key of extractFrontendKeys(await fs.readFile(file, 'utf8'))) {
      keys.add(key)
    }
  }
  const navFile = path.join(ROOT, 'web', 'src', 'lib', 'local-ext-nav.ts')
  for (const key of extractFrontendKeys(await fs.readFile(navFile, 'utf8'))) {
    keys.add(key)
  }
  for (const file of await walk(path.join(ROOT, 'ext'), '.go')) {
    if (file.endsWith('_test.go')) continue
    for (const key of extractBackendKeys(await fs.readFile(file, 'utf8'))) {
      keys.add(key)
    }
  }
  return keys
}

async function main() {
  const translations = JSON.parse(
    await fs.readFile(TRANSLATIONS_FILE, 'utf8')
  )
  const sourceKeys = await collectSourceKeys()
  const allKeys = new Set([...sourceKeys, ...Object.keys(translations)])
  const summary = {}

  for (const [locale, filename] of Object.entries(LOCALE_FILES)) {
    const full = path.join(LOCALES_DIR, filename)
    const json = JSON.parse(await fs.readFile(full, 'utf8'))
    if (!json.translation || typeof json.translation !== 'object') {
      throw new Error(`${filename}: missing translation object`)
    }
    const existing = json.translation
    const missing = [...allKeys]
      .filter((key) => !(key in existing))
      .sort((a, b) => a.localeCompare(b))
    const unresolved = []
    let updated = 0
    for (const key of missing) {
      if (locale === 'en') {
        existing[key] = key
        continue
      }
      const translationKey = locale === 'zh-TW' ? 'zhTW' : locale
      const value = translations[key]?.[translationKey]
      if (typeof value === 'string' && value.length > 0) {
        existing[key] = value
      } else {
        existing[key] = key
        unresolved.push(key)
      }
    }
    if (locale !== 'en') {
      const translationKey = locale === 'zh-TW' ? 'zhTW' : locale
      for (const [key, value] of Object.entries(translations)) {
        if (existing[key] !== key) continue
        const translated = value?.[translationKey]
        if (
          typeof translated === 'string' &&
          translated.length > 0 &&
          translated !== key
        ) {
          existing[key] = translated
          updated += 1
        }
      }
    }
    await fs.writeFile(full, stableStringify(json), 'utf8')
    summary[locale] = {
      added: missing.length,
      updated,
      unresolved: unresolved.length,
    }
  }

  console.log(JSON.stringify(summary, null, 2))
}

main().catch((error) => {
  console.error(error)
  process.exitCode = 1
})
