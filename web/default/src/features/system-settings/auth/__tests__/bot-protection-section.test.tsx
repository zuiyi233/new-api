// @vitest-environment jsdom
import React from 'react'
import { render, fireEvent, waitFor, cleanup } from '@testing-library/react'
import { describe, expect, it, beforeEach, afterEach, vi } from 'vitest'
import { BotProtectionSection } from '../bot-protection-section'

// 覆盖 2026-09-12 修复的契约：父级重渲染（defaultValues 引用重建、内容未变）
// 不得回滚用户输入；首击保存必须提交用户改动；无改动提交给出可见提示。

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
  TurnstileCheckEnabled: false,
  TurnstileSiteKey: 'site-key',
  TurnstileSecretKey: 'secret-key',
}

const renderSection = () =>
  render(
    React.createElement(BotProtectionSection, {
      defaultValues: structuredClone(baseDefaults),
    })
  )

const getSiteKeyInput = (container: HTMLElement) =>
  container.querySelector<HTMLInputElement>('input[name="TurnstileSiteKey"]')!

describe('BotProtectionSection save behavior (2026-09-12 fix)', () => {
  afterEach(cleanup)

  beforeEach(() => {
    mocks.mutateAsync.mockClear()
    mocks.mutateAsync.mockResolvedValue({ success: true })
    mocks.toastInfo.mockClear()
  })

  it('keeps user input when parent rerenders with equal content (new defaultValues reference)', () => {
    const { rerender, container } = renderSection()
    fireEvent.change(getSiteKeyInput(container), {
      target: { value: 'new-site-key' },
    })
    expect(getSiteKeyInput(container).value).toBe('new-site-key')

    // 父级重渲染：新引用、相同内容（options refetch 后的典型形态）
    rerender(
      React.createElement(BotProtectionSection, {
        defaultValues: structuredClone(baseDefaults),
      })
    )
    expect(getSiteKeyInput(container).value).toBe('new-site-key')
  })

  it('submits the user change on the first save', async () => {
    const { container } = renderSection()
    fireEvent.change(getSiteKeyInput(container), {
      target: { value: 'new-site-key' },
    })

    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.mutateAsync).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync.mock.calls[0][0].key).toBe('TurnstileSiteKey')
    expect(mocks.mutateAsync.mock.calls[0][0].value).toBe('new-site-key')
  })

  it('shows a visible hint instead of silently skipping when nothing changed', async () => {
    const { container } = renderSection()
    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.toastInfo).toHaveBeenCalledTimes(1))
    expect(mocks.toastInfo.mock.calls[0][0]).toBe('No changes to save')
    expect(mocks.mutateAsync).not.toHaveBeenCalled()
  })
})
