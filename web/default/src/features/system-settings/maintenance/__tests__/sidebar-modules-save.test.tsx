// @vitest-environment jsdom
import { describe, expect, it, beforeEach, afterEach, vi } from 'vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import React from 'react'
import { SidebarModulesSection } from '../sidebar-modules-section'

// 覆盖 2026-09-12 修复的契约：父级重渲染（config 引用重建、内容未变）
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
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('sonner', () => ({
  toast: { info: mocks.toastInfo, error: vi.fn(), success: vi.fn() },
}))

const baseConfig = {
  chat: { enabled: true, playground: true, chat: true, chat2link: false },
  console: {
    enabled: true,
    detail: true,
    token: true,
    log: true,
    midjourney: true,
    task: true,
  },
  personal: { enabled: true, topup: true, personal: true, order_claim: false },
  admin: {
    enabled: true,
    channel: true,
    models: true,
    redemption: true,
    user: true,
    setting: true,
    subscription: false,
    code_center: false,
    registration_code: false,
    subscription_code: false,
    code_publication: false,
    order_claim_admin: false,
  },
}

const renderSection = () =>
  render(
    React.createElement(SidebarModulesSection, {
      config: structuredClone(baseConfig),
      initialSerialized: JSON.stringify(baseConfig),
    })
  )

const toggleChat2link = () => {
  const sw = screen.getAllByRole('switch', { name: /chat2link/i })[0]
  fireEvent.click(sw)
  expect(sw.getAttribute('aria-checked')).toBe('true')
}

describe('SidebarModulesSection save behavior (2026-09-12 fix)', () => {
  afterEach(cleanup)

  beforeEach(() => {
    mocks.mutateAsync.mockClear()
    mocks.mutateAsync.mockResolvedValue({ success: true })
    mocks.toastInfo.mockClear()
  })

  it('keeps user toggles when parent rerenders with equal content (new config reference)', () => {
    const { rerender } = renderSection()
    toggleChat2link()

    // 父级重渲染：新引用、相同内容（options refetch 后的典型形态）
    rerender(
      <SidebarModulesSection
        config={structuredClone(baseConfig)}
        initialSerialized={JSON.stringify(baseConfig)}
      />
    )
    expect(screen.getAllByRole('switch', { name: /chat2link/i })[0].getAttribute('aria-checked')).toBe('true')
  })

  it('submits the user change on the first save', async () => {
    const { container } = renderSection()
    toggleChat2link()

    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.mutateAsync).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync.mock.calls[0][0].key).toBe('SidebarModulesAdmin')
    expect(mocks.mutateAsync.mock.calls[0][0].value).toContain('"chat2link":true')
  })

  it('shows a visible hint instead of silently skipping when nothing changed', async () => {
    const { container } = renderSection()
    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.toastInfo).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync).not.toHaveBeenCalled()
  })
})
