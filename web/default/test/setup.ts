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
import { vi } from 'bun:test'
import { JSDOM } from 'jsdom'

const dom = new JSDOM('<!doctype html><html><body></body></html>', {
  url: 'http://new-api.local/',
})

const { window } = dom

declare global {
  // eslint-disable-next-line no-var
  var window: typeof window
  // eslint-disable-next-line no-var
  var document: typeof window.document
  // eslint-disable-next-line no-var
  var navigator: typeof window.navigator
  // eslint-disable-next-line no-var
  var HTMLElement: typeof window.HTMLElement
  // eslint-disable-next-line no-var
  var Node: typeof window.Node
  // eslint-disable-next-line no-var
  var MutationObserver: typeof window.MutationObserver
  // eslint-disable-next-line no-var
  var getComputedStyle: typeof window.getComputedStyle
  // eslint-disable-next-line no-var
  var localStorage: Storage
  // eslint-disable-next-line no-var
  var sessionStorage: Storage
}

globalThis.window = window
globalThis.document = window.document
globalThis.navigator = window.navigator
globalThis.HTMLElement = window.HTMLElement
globalThis.Node = window.Node
globalThis.MutationObserver = window.MutationObserver
globalThis.getComputedStyle = window.getComputedStyle
globalThis.localStorage = window.localStorage
globalThis.sessionStorage = window.sessionStorage

window.matchMedia = (query: string): MediaQueryList =>
  ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  }) as MediaQueryList

window.requestAnimationFrame = (callback: FrameRequestCallback): number =>
  window.setTimeout(() => callback(performance.now()), 0)
window.cancelAnimationFrame = (handle: number): void =>
  window.clearTimeout(handle)

// Base UI / floating-ui 直接引用全局 Element 与 requestAnimationFrame
// (而非 window 属性),jsdom 环境下必须补齐,否则渲染 Tooltip 等组件会抛
// ReferenceError。仅在缺失时定义,不影响已有全局。
if (typeof globalThis.Element === 'undefined') {
  Object.defineProperty(globalThis, 'Element', {
    configurable: true,
    value: window.Element,
  })
}
if (typeof globalThis.requestAnimationFrame === 'undefined') {
  globalThis.requestAnimationFrame = window.requestAnimationFrame.bind(window)
  globalThis.cancelAnimationFrame = window.cancelAnimationFrame.bind(window)
}
// antd-style 等库引用裸 matchMedia(而非 window.matchMedia),jsdom 环境下同样
// 需要补齐,否则组件渲染时抛 ReferenceError。仅在缺失时定义。
if (typeof globalThis.matchMedia === 'undefined') {
  globalThis.matchMedia = window.matchMedia.bind(window)
}
// @pierre/diffs 在模块顶层注册自定义元素,同样检查裸 customElements。
if (typeof globalThis.customElements === 'undefined') {
  globalThis.customElements = window.customElements
}
// vitest 的 vi.hoisted 在 bun 中不存在,而既有测试文件用它把 mock 数据提到
// vi.mock 工厂之前。这里补一个立即求值的同义实现,让这些文件能在 bun 下运行。
const bunVi = vi as unknown as { hoisted?: <T>(factory: () => T) => T }
if (typeof bunVi.hoisted !== 'function') {
  bunVi.hoisted = <T,>(factory: () => T): T => factory()
}

class ResizeObserverMock {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

Object.defineProperty(globalThis, 'ResizeObserver', {
  configurable: true,
  value: ResizeObserverMock,
})

Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
  configurable: true,
  value: () => undefined,
})

if (!window.IntersectionObserver) {
  class IntersectionObserverMock {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
    takeRecords(): IntersectionObserverEntry[] {
      return []
    }
  }
  Object.defineProperty(globalThis, 'IntersectionObserver', {
    configurable: true,
    value: IntersectionObserverMock,
  })
}
