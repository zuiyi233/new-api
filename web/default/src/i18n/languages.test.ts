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

import { convertDetectedLanguage, normalizeInterfaceLanguage } from './languages'

describe('convertDetectedLanguage', () => {
  test('maps browser BCP-47 Chinese tags onto the local zh resource code', () => {
    expect(convertDetectedLanguage('zh-TW')).toBe('zh')
    expect(convertDetectedLanguage('zh-HK')).toBe('zh')
    expect(convertDetectedLanguage('zh-MO')).toBe('zh')
    expect(convertDetectedLanguage('zh-Hant-TW')).toBe('zh')
    expect(convertDetectedLanguage('zh')).toBe('zh')
    expect(convertDetectedLanguage('zh-CN')).toBe('zh')
    expect(convertDetectedLanguage('zh-Hans')).toBe('zh')
  })

  test('keeps already-normalized zh codes stable (localStorage round-trip)', () => {
    // LOCAL-ADAPT: upstream 5fe8917be mechanism — i18next caches the interface
    // code and re-runs this converter on it at every page load, so a value that
    // does not survive the round-trip permanently flips the user's language.
    // The local build has no zh-TW locale (deleted intentionally), so every
    // Chinese variant must collapse to the single stable `zh` code.
    expect(convertDetectedLanguage('zh')).toBe('zh')
    expect(convertDetectedLanguage('zhtw')).toBe('zh')
    expect(convertDetectedLanguage('zhcn')).toBe('zh')
    expect(normalizeInterfaceLanguage('zh')).toBe('zh')
    expect(normalizeInterfaceLanguage('zh-TW')).toBe('zh')
    expect(normalizeInterfaceLanguage('zhCN')).toBe('zh')
    expect(normalizeInterfaceLanguage('zhtw')).toBe('zh')
  })

  test('passes non-Chinese values through unchanged', () => {
    expect(convertDetectedLanguage('en')).toBe('en')
    expect(convertDetectedLanguage('fr-FR')).toBe('fr-FR')
    expect(convertDetectedLanguage('ja')).toBe('ja')
    expect(normalizeInterfaceLanguage('en')).toBe('en')
    expect(normalizeInterfaceLanguage('fr')).toBe('fr')
    expect(normalizeInterfaceLanguage('ja')).toBe('ja')
  })
})
