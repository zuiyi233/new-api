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
// LOCAL-ADAPT: upstream 6549a17ed — 流转图标签与激活节点描边跟随主题文字色。
import { describe, expect, test } from 'vitest'
import { buildFlowSankeySpec } from '../flow'

// resolveThemeColor 本身依赖浏览器真实的 CSS 变量解析与 canvas 归一化
// （jsdom 不解析 var()、也没有 canvas 2d 上下文），因此这里只固定图表侧的
// 颜色应用契约。
describe('flow Sankey theme colors', () => {
  test('draws labels and the active node outline in the given text color', () => {
    const spec = buildFlowSankeySpec(
      { nodes: [], links: [] },
      'Flow',
      undefined,
      undefined,
      'rgba(245, 245, 245, 1.00)'
    )

    expect(spec.label.style.fill).toBe('rgba(245, 245, 245, 1.00)')
    expect(spec.node.style.stroke({ datum: { highlighted: true } })).toBe(
      'rgba(245, 245, 245, 1.00)'
    )
  })

  test('falls back to the legacy label color when no text color is passed', () => {
    const spec = buildFlowSankeySpec({ nodes: [], links: [] }, 'Flow')

    expect(spec.label.style.fill).toBe('#475569')
    expect(spec.node.style.stroke({ datum: { highlighted: true } })).toBe(
      'rgba(15, 23, 42, 0.7)'
    )
  })
})
