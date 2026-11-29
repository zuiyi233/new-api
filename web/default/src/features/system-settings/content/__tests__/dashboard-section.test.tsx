// @vitest-environment jsdom
import {
  render,
  screen,
  fireEvent,
  waitFor,
  cleanup,
} from '@testing-library/react'
import {
  describe,
  expect,
  it,
  beforeEach,
  afterEach,
  beforeAll,
  vi,
} from 'vitest'
import { DashboardSection } from '../dashboard-section'

// 覆盖 2026-09-12 修复的契约：父级重渲染（defaultValues 引用重建、内容未变）
// 不得回滚用户输入；首击保存必须提交用户改动；无改动提交给出可见提示。

// jsdom 未实现 matchMedia（本区块的 Select 组件经 useMediaQuery 依赖它）
beforeAll(() => {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }))
})

const mocks = vi.hoisted(() => ({
  mutateAsync: vi.fn().mockResolvedValue({ success: true }),
  toastInfo: vi.fn(),
}))

vi.mock('../../hooks/use-update-option', () => ({
  useUpdateOption: () => ({
    mutateAsync: mocks.mutateAsync,
    isPending: false,
  }),
}))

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

vi.mock('sonner', () => ({
  toast: { info: mocks.toastInfo, error: vi.fn(), success: vi.fn() },
}))

const baseDefaults = {
  DataExportEnabled: false,
  DataExportInterval: 60,
  DataExportDefaultTime: 'hour' as const,
  'console_setting.page_background_url': '',
}

const renderSection = () =>
  render(<DashboardSection defaultValues={structuredClone(baseDefaults)} />)

const toggleDataExport = () => {
  const sw = screen.getByRole('switch')
  fireEvent.click(sw)
  expect(sw.getAttribute('aria-checked')).toBe('true')
}

describe('DashboardSection save behavior (2026-09-12 fix)', () => {
  afterEach(cleanup)

  beforeEach(() => {
    mocks.mutateAsync.mockClear()
    mocks.mutateAsync.mockResolvedValue({ success: true })
    mocks.toastInfo.mockClear()
  })

  it('keeps user toggles when parent rerenders with equal content (new defaultValues reference)', () => {
    const { rerender } = renderSection()
    toggleDataExport()

    // 父级重渲染：新引用、相同内容（options refetch 后的典型形态）
    rerender(<DashboardSection defaultValues={structuredClone(baseDefaults)} />)
    expect(screen.getByRole('switch').getAttribute('aria-checked')).toBe('true')
  })

  it('submits the user change on the first save', async () => {
    const { container } = renderSection()
    toggleDataExport()

    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.mutateAsync).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync.mock.calls[0][0]).toEqual({
      key: 'DataExportEnabled',
      value: true,
    })
  })

  it('shows a visible hint instead of silently skipping when nothing changed', async () => {
    const { container } = renderSection()
    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.toastInfo).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync).not.toHaveBeenCalled()
  })
})
