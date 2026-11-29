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
// @vitest-environment jsdom
// LOCAL-ADAPT: upstream b4be2a784 — 新增定价分组插到列表最前面而不是末尾。
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { GroupRatioVisualEditor } from '../group-ratio-visual-editor'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    // bun 的 vi.mock 在整个测试进程内生效,这里的 stub 会泄漏到后加载的
    // 测试文件,因此必须把占位符替换成传入的值,否则后续断言查不到文案。
    t: (key: string, options?: Record<string, unknown>) =>
      Object.entries(options ?? {}).reduce(
        (text, [name, value]) =>
          text.split('{{' + name + '}}').join(String(value)),
        key
      ),
    i18n: {
      language: 'en',
      resolvedLanguage: 'en',
      changeLanguage: () => Promise.resolve(),
    },
  }),
}))

function installDomPolyfills() {
  if (typeof window === 'undefined') return

  if (!window.matchMedia) {
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      configurable: true,
      value: (query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
        addListener: () => undefined,
        removeListener: () => undefined,
        dispatchEvent: () => false,
      }),
    })
  }
  if (!window.requestAnimationFrame) {
    window.requestAnimationFrame = (callback: FrameRequestCallback) =>
      window.setTimeout(() => callback(performance.now()), 0)
    window.cancelAnimationFrame = (handle: number) =>
      window.clearTimeout(handle)
  }
  if (!window.ResizeObserver) {
    class ResizeObserverStub {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    Object.defineProperty(window, 'ResizeObserver', {
      writable: true,
      configurable: true,
      value: ResizeObserverStub,
    })
  }
}

const defaults = {
  groupRatio: JSON.stringify({ default: 1, vip: 0.8 }, null, 2),
  topupGroupRatio: JSON.stringify({}, null, 2),
  userUsableGroups: JSON.stringify(
    { default: 'Standard access', vip: 'Premium access' },
    null,
    2
  ),
  groupGroupRatio: JSON.stringify({}, null, 2),
  autoGroups: '[]',
}

function renderEditor() {
  const onChange = vi.fn()
  const utils = render(
    <GroupRatioVisualEditor
      groupRatio={defaults.groupRatio}
      topupGroupRatio={defaults.topupGroupRatio}
      userUsableGroups={defaults.userUsableGroups}
      groupGroupRatio={defaults.groupGroupRatio}
      autoGroups={defaults.autoGroups}
      onChange={onChange}
    />
  )
  return { ...utils, onChange }
}

/** Pricing-group rows are rendered row-major (name then description), so the
 *  name input of each selectable row is the textbox at the even index of the
 *  row block. All rows in this fixture are selectable. */
function pricingGroupNameInputs(): string[] {
  return screen
    .getAllByRole<HTMLInputElement>('textbox')
    .filter((_input, index) => index % 2 === 0)
    .map((input) => input.value)
}

/** Last value emitted for a field by the editor's onChange. */
function lastSavedValue(
  onChange: ReturnType<typeof vi.fn>,
  field: string
): string {
  const calls = onChange.mock.calls.filter((call) => call[0] === field)
  return calls[calls.length - 1][1] as string
}

beforeEach(() => {
  installDomPolyfills()
})

afterEach(() => {
  cleanup()
})

describe('group pricing table', () => {
  test('prepends newly added groups instead of appending them', () => {
    const { onChange } = renderEditor()
    const addGroupButton = screen.getAllByRole('button', {
      name: 'Add group',
    })[0]

    fireEvent.click(addGroupButton)
    expect(pricingGroupNameInputs()).toEqual(['group_1', 'default', 'vip'])

    fireEvent.click(addGroupButton)
    // 连续新增：后加的 group_2 在 group_1 之前，均已置顶。
    expect(pricingGroupNameInputs()).toEqual([
      'group_2',
      'group_1',
      'default',
      'vip',
    ])

    // 保存输出只增不删，原有分组配置保持不变。
    expect(JSON.parse(lastSavedValue(onChange, 'GroupRatio'))).toEqual({
      group_2: 1,
      group_1: 1,
      default: 1,
      vip: 0.8,
    })
    expect(JSON.parse(lastSavedValue(onChange, 'UserUsableGroups'))).toEqual({
      group_2: '',
      group_1: '',
      default: 'Standard access',
      vip: 'Premium access',
    })
  })
})
