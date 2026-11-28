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
import { z } from 'zod'
import type {
  MarketplaceIndexVersion,
  MarketplacePlugin,
  PluginMetaPreview,
  PluginPreviewField,
  PluginPreviewValues,
} from '../types'
import { MAX_PLUGIN_SOURCE_BYTES, pluginSourceByteLength } from './plugin-url'

const nonemptyString = z.string().min(1)
export const pluginProtocolClaimsSchema = z.array(
  z.union([
    nonemptyString,
    z.object({
      name: nonemptyString,
      models: z.array(nonemptyString).optional(),
      supports: z.array(z.enum(['stream', 'sync', 'background'])).optional(),
    }),
  ])
)

const previewSchemas = {
  models: z.array(nonemptyString),
  protocols: pluginProtocolClaimsSchema,
  routes: z.array(
    z.object({
      method: nonemptyString,
      path: nonemptyString,
      type: z.enum(['submit', 'query', 'dynamic']),
      models: z.array(nonemptyString).optional(),
    })
  ),
  channelTypes: z.array(z.number().int().nonnegative()),
  baseUrl: z.string(),
  allowedHosts: z.array(nonemptyString),
  auth: z
    .union([z.string(), z.object({ type: z.string() })])
    .transform((auth) => (typeof auth === 'string' ? auth : auth.type)),
}

/**
 * The static metadata preview reads a plugin's `meta` literal without ever
 * compiling or running the plugin: a tokenizer and a literal-only parser, no
 * code evaluation. Anything dynamic (a function call, a spread, a computed
 * key, an identifier that is not a local constant) makes the preview
 * unavailable rather than guessing.
 */
type Token =
  | { kind: 'name'; value: string }
  | { kind: 'string'; value: string }
  | { kind: 'number'; value: string }
  | { kind: 'punct'; value: string }

type StaticValue =
  | string
  | number
  | boolean
  | null
  | StaticValue[]
  | { [key: string]: StaticValue }

const unresolved = Symbol('unresolved static metadata')

const PUNCTUATORS = [
  '...',
  '=>',
  '===',
  '!==',
  '...',
  '{',
  '}',
  '[',
  ']',
  '(',
  ')',
  ':',
  ',',
  ';',
  '=',
  '+',
  '-',
  '.',
  '?',
  '/',
  '*',
  '<',
  '>',
  '!',
  '&',
  '|',
  '%',
]

function tokenize(source: string): Token[] {
  const tokens: Token[] = []
  let index = 0
  while (index < source.length) {
    const character = source[index]
    if (/\s/.test(character)) {
      index += 1
      continue
    }
    if (character === '/' && source[index + 1] === '/') {
      const end = source.indexOf('\n', index)
      index = end < 0 ? source.length : end + 1
      continue
    }
    if (character === '/' && source[index + 1] === '*') {
      const end = source.indexOf('*/', index + 2)
      index = end < 0 ? source.length : end + 2
      continue
    }
    if (character === '"' || character === "'" || character === '`') {
      const read = readStringToken(source, index)
      if (!read) return tokens
      tokens.push({ kind: 'string', value: read.value })
      index = read.end
      continue
    }
    if (/[0-9]/.test(character)) {
      const match = /^[0-9][0-9_]*(\.[0-9]+)?([eE][+-]?[0-9]+)?/.exec(
        source.slice(index)
      )
      const value = match?.[0] ?? character
      tokens.push({ kind: 'number', value })
      index += value.length
      continue
    }
    if (/[A-Za-z_$]/.test(character)) {
      const match = /^[A-Za-z_$][A-Za-z0-9_$]*/.exec(source.slice(index))
      const value = match?.[0] ?? character
      tokens.push({ kind: 'name', value })
      index += value.length
      continue
    }
    const punctuator = PUNCTUATORS.find((item) =>
      source.startsWith(item, index)
    )
    if (punctuator) {
      tokens.push({ kind: 'punct', value: punctuator })
      index += punctuator.length
      continue
    }
    // An unknown character (a regex literal, a template interpolation) makes
    // the source unreadable for this preview.
    return []
  }
  return tokens
}

function readStringToken(
  source: string,
  start: number
): { value: string; end: number } | null {
  const quote = source[start]
  let value = ''
  let index = start + 1
  while (index < source.length) {
    const character = source[index]
    if (character === quote) {
      return { value, end: index + 1 }
    }
    if (quote === '`' && character === '$' && source[index + 1] === '{') {
      return null
    }
    if (character !== '\\') {
      value += character
      index += 1
      continue
    }
    const escape = source[index + 1]
    if (escape === undefined) return null
    const escapes: Record<string, string> = {
      b: '\b',
      f: '\f',
      n: '\n',
      r: '\r',
      t: '\t',
      v: '\v',
      '0': '\0',
    }
    if (Object.hasOwn(escapes, escape)) {
      value += escapes[escape]
      index += 2
      continue
    }
    if (escape === '\n') {
      index += 2
      continue
    }
    if (escape === 'u' || escape === 'x') {
      const braced = escape === 'u' && source[index + 2] === '{'
      const start2 = index + (braced ? 3 : 2)
      const length = braced
        ? source.indexOf('}', start2) - start2
        : escape === 'x'
          ? 2
          : 4
      const digits = source.slice(start2, start2 + length)
      if (length < 1 || !/^[0-9a-f]+$/i.test(digits)) return null
      const code = Number.parseInt(digits, 16)
      if (code > 0x10ffff) return null
      value += String.fromCodePoint(code)
      index = start2 + length + (braced ? 1 : 0)
      continue
    }
    value += escape
    index += 2
  }
  return null
}

type ConstantMap = Map<string, Token[]>

/** The tokens of every top-level `const NAME = ...` a literal may reference. */
function collectConstants(tokens: Token[]): ConstantMap {
  const constants: ConstantMap = new Map()
  for (let index = 0; index + 3 < tokens.length; index += 1) {
    if (!isName(tokens[index], 'const')) continue
    const nameToken = tokens[index + 1]
    if (nameToken?.kind !== 'name' || !isPunct(tokens[index + 2], '=')) {
      continue
    }
    constants.set(
      nameToken.value,
      tokens.slice(index + 3, statementEnd(tokens, index + 3))
    )
  }
  return constants
}

function statementEnd(tokens: Token[], start: number): number {
  let depth = 0
  for (let index = start; index < tokens.length; index += 1) {
    const token = tokens[index]
    if (isPunct(token, '{') || isPunct(token, '[') || isPunct(token, '(')) {
      depth += 1
    } else if (
      isPunct(token, '}') ||
      isPunct(token, ']') ||
      isPunct(token, ')')
    ) {
      depth -= 1
    } else if (depth === 0 && isPunct(token, ';')) {
      return index
    }
  }
  return tokens.length
}

function isPunct(token: Token | undefined, value: string): boolean {
  return token?.kind === 'punct' && token.value === value
}

function isName(token: Token | undefined, value: string): boolean {
  return token?.kind === 'name' && token.value === value
}

type ParseState = {
  tokens: Token[]
  constants: ConstantMap
  visited: Set<string>
  budget: number
}

/** Parse a literal expression from tokens, returning the tokens consumed. */
function parseLiteral(
  state: ParseState,
  start: number
): { value: StaticValue | typeof unresolved; end: number } {
  state.budget -= 1
  if (state.budget <= 0) return { value: unresolved, end: start }
  const token = state.tokens[start]
  if (!token) return { value: unresolved, end: start }
  if (token.kind === 'string') return { value: token.value, end: start + 1 }
  if (token.kind === 'number') {
    const value = Number(token.value.replaceAll('_', ''))
    return Number.isFinite(value)
      ? { value, end: start + 1 }
      : { value: unresolved, end: start + 1 }
  }
  if (token.kind === 'punct' && (token.value === '-' || token.value === '+')) {
    const operand = parseLiteral(state, start + 1)
    if (typeof operand.value !== 'number') {
      return { value: unresolved, end: operand.end }
    }
    return {
      value: token.value === '-' ? -operand.value : operand.value,
      end: operand.end,
    }
  }
  if (token.kind === 'punct' && token.value === '{') {
    return parseObjectLiteral(state, start)
  }
  if (token.kind === 'punct' && token.value === '[') {
    return parseArrayLiteral(state, start)
  }
  if (token.kind === 'name') {
    if (token.value === 'true') return { value: true, end: start + 1 }
    if (token.value === 'false') return { value: false, end: start + 1 }
    if (token.value === 'null') return { value: null, end: start + 1 }
    const constant = state.constants.get(token.value)
    if (!constant || state.visited.has(token.value)) {
      return { value: unresolved, end: start + 1 }
    }
    state.visited.add(token.value)
    const parsed = parseLiteral(
      { ...state, tokens: constant, visited: state.visited },
      0
    )
    state.visited.delete(token.value)
    return { value: parsed.value, end: start + 1 }
  }
  return { value: unresolved, end: start + 1 }
}

function parseObjectLiteral(
  state: ParseState,
  start: number
): { value: StaticValue | typeof unresolved; end: number } {
  const result: { [key: string]: StaticValue } = Object.create(null)
  let index = start + 1
  while (index < state.tokens.length) {
    const token = state.tokens[index]
    if (isPunct(token, '}')) return { value: result, end: index + 1 }
    if (isPunct(token, ',')) {
      index += 1
      continue
    }
    if (
      !token ||
      (token.kind !== 'name' &&
        token.kind !== 'string' &&
        token.kind !== 'number')
    ) {
      return { value: unresolved, end: index }
    }
    const key = token.value
    if (key === '__proto__' || isPunct(state.tokens[index + 1], '...')) {
      return { value: unresolved, end: index }
    }
    if (!isPunct(state.tokens[index + 1], ':')) {
      return { value: unresolved, end: index }
    }
    const value = parseLiteral(state, index + 2)
    if (value.value === unresolved) {
      return { value: unresolved, end: value.end }
    }
    result[key] = value.value
    index = value.end
  }
  return { value: unresolved, end: index }
}

function parseArrayLiteral(
  state: ParseState,
  start: number
): { value: StaticValue | typeof unresolved; end: number } {
  const result: StaticValue[] = []
  let index = start + 1
  let expectsValue = true
  while (index < state.tokens.length) {
    const token = state.tokens[index]
    if (isPunct(token, ']')) {
      return expectsValue
        ? { value: unresolved, end: index + 1 }
        : { value: result, end: index + 1 }
    }
    if (isPunct(token, ',')) {
      if (expectsValue) return { value: unresolved, end: index }
      expectsValue = true
      index += 1
      continue
    }
    if (!expectsValue) return { value: unresolved, end: index }
    if (isPunct(token, '...')) return { value: unresolved, end: index }
    const value = parseLiteral(state, index)
    if (value.value === unresolved) {
      return { value: unresolved, end: value.end }
    }
    result.push(value.value)
    expectsValue = false
    index = value.end
  }
  return { value: unresolved, end: index }
}

/** The tokens of the `export const meta = ...` initializer, when unique. */
function findMetaLiteral(tokens: Token[]): Token[] | null {
  let start = -1
  for (let index = 0; index + 4 < tokens.length; index += 1) {
    if (
      isName(tokens[index], 'export') &&
      isName(tokens[index + 1], 'const') &&
      isName(tokens[index + 2], 'meta') &&
      isPunct(tokens[index + 3], '=')
    ) {
      if (start >= 0) return null
      start = index + 4
      break
    }
  }
  if (start < 0) return null
  // A reference elsewhere may mutate or pass the object to arbitrary code.
  const references = tokens.filter((token) => isName(token, 'meta')).length
  if (references !== 1) return null
  const end = statementEnd(tokens, start)
  return tokens.slice(start, end)
}

/** Inspect literal declarations and safe local constants. Never compile or run the plugin. */
export function parsePluginMetaPreview(source: string): PluginMetaPreview {
  const fields = Object.fromEntries(
    Object.keys(previewSchemas).map((key) => [key, { state: 'unknown' }])
  ) as PluginMetaPreview['fields']
  const result: PluginMetaPreview = { status: 'unavailable', fields }
  if (pluginSourceByteLength(source) > MAX_PLUGIN_SOURCE_BYTES) return result
  const tokens = tokenize(source)
  if (tokens.length === 0) return result
  const metaTokens = findMetaLiteral(tokens)
  if (!metaTokens) return result
  const parsed = parseLiteral(
    {
      tokens: metaTokens,
      constants: collectConstants(tokens),
      visited: new Set(['meta']),
      budget: 32_768,
    },
    0
  )
  if (
    parsed.value === unresolved ||
    !parsed.value ||
    typeof parsed.value !== 'object' ||
    Array.isArray(parsed.value)
  ) {
    return result
  }
  const properties = parsed.value as { [key: string]: StaticValue }
  result.status = 'parsed'
  for (const key of Object.keys(
    previewSchemas
  ) as (keyof PluginPreviewValues)[]) {
    if (!Object.hasOwn(properties, key)) {
      fields[key] = { state: 'missing', origin: 'source' }
      continue
    }
    const validated = previewSchemas[key].safeParse(properties[key])
    if (!validated.success) {
      result.status = 'partial'
      continue
    }
    Object.assign(fields, {
      [key]: { state: 'value', value: validated.data, origin: 'source' },
    })
  }
  return result
}

/** Source absence is a fact; only unresolved source fields fall back to index hints. */
export function resolvePluginMetaPreview(
  plugin: MarketplacePlugin,
  version: MarketplaceIndexVersion | undefined,
  source: PluginMetaPreview | undefined
): PluginMetaPreview['fields'] {
  const latest = version?.version === plugin.latest
  const index = {
    models: latest ? plugin.models : undefined,
    protocols: latest ? plugin.protocols : undefined,
    channelTypes: latest ? plugin.channelTypes : undefined,
    routes: undefined,
    baseUrl: version?.baseUrl,
    allowedHosts: version?.allowedHosts,
    auth: version?.auth,
  }
  const fields = {} as PluginMetaPreview['fields']
  for (const key of Object.keys(
    previewSchemas
  ) as (keyof PluginPreviewValues)[]) {
    const fromSource = source?.fields[key]
    let field: PluginPreviewField<unknown> = fromSource ?? { state: 'unknown' }
    if (!fromSource || fromSource.state === 'unknown') {
      const parsed = previewSchemas[key].safeParse(index[key])
      if (parsed.success) {
        field = { state: 'value', value: parsed.data, origin: 'index' }
      }
    }
    Object.assign(fields, { [key]: field })
  }
  return fields
}
