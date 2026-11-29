// @vitest-environment jsdom
import {
  act,
  render,
  screen,
  fireEvent,
  waitFor,
  cleanup,
} from '@testing-library/react'
import { describe, expect, it, beforeEach, afterEach, vi } from 'vitest'
import { ClaudeSettingsCard } from '../claude-settings-card'
import { GeminiSettingsCard } from '../gemini-settings-card'

// 覆盖 2026-09-12 修复的契约：父级 registry 每次渲染重建 defaultValues 引用，
// 序列化门控 reset 不得回滚用户输入；保存成功后差量基线同步为已保存值，
// 再次提交给出可见提示而非重复提交；空差量提交必须有 toast 提示。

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

const claudeDefaults = {
  claude: {
    model_headers_settings: '{"claude-3-haiku-20240307": 4096}',
    default_max_tokens: '{}',
    thinking_adapter_enabled: false,
    thinking_adapter_budget_tokens_percentage: '0.6',
  },
}

const geminiDefaults = {
  gemini: {
    safety_settings: '{}',
    version_settings: '{}',
    supported_imagine_models: '[]',
    thinking_adapter_enabled: false,
    thinking_adapter_budget_tokens_percentage: '0.6',
    function_call_thought_signature_enabled: true,
    remove_function_response_id_enabled: true,
  },
}

describe('ClaudeSettingsCard reset gating and diff baseline', () => {
  afterEach(cleanup)

  beforeEach(() => {
    mocks.mutateAsync.mockClear()
    mocks.mutateAsync.mockResolvedValue({ success: true })
    mocks.toastInfo.mockClear()
  })

  it('keeps user edits when parent rerenders with equal content (new reference)', () => {
    const { rerender } = render(
      <ClaudeSettingsCard defaultValues={{ ...claudeDefaults }} />
    )

    fireEvent.change(screen.getByDisplayValue('0.6'), {
      target: { value: '0.7' },
    })
    expect(screen.getByDisplayValue('0.7')).toBeTruthy()

    // 父级重渲染：新引用、相同内容（options refetch 后的典型形态）
    rerender(<ClaudeSettingsCard defaultValues={{ ...claudeDefaults }} />)
    expect(screen.getByDisplayValue('0.7')).toBeTruthy()
  })

  it('submits only the user-changed key on first save', async () => {
    const { container } = render(
      <ClaudeSettingsCard defaultValues={{ ...claudeDefaults }} />
    )

    fireEvent.change(screen.getByDisplayValue('0.6'), {
      target: { value: '0.7' },
    })
    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.mutateAsync).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync.mock.calls[0][0]).toEqual({
      key: 'claude.thinking_adapter_budget_tokens_percentage',
      value: 0.7,
    })
  })

  it('resubmits show a visible hint after save synced the baseline', async () => {
    const { container } = render(
      <ClaudeSettingsCard defaultValues={{ ...claudeDefaults }} />
    )

    fireEvent.change(screen.getByDisplayValue('0.6'), {
      target: { value: '0.7' },
    })
    fireEvent.submit(container.querySelector('form')!)
    await waitFor(() => expect(mocks.mutateAsync).toHaveBeenCalledTimes(1))
    await act(async () => {})

    fireEvent.submit(container.querySelector('form')!)
    await waitFor(() => expect(mocks.toastInfo).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync).toHaveBeenCalledTimes(1)
  })

  it('shows a visible hint instead of silently skipping when nothing changed', async () => {
    const { container } = render(
      <ClaudeSettingsCard defaultValues={{ ...claudeDefaults }} />
    )

    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.toastInfo).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync).not.toHaveBeenCalled()
  })
})

describe('GeminiSettingsCard reset gating and diff baseline', () => {
  afterEach(cleanup)

  beforeEach(() => {
    mocks.mutateAsync.mockClear()
    mocks.mutateAsync.mockResolvedValue({ success: true })
    mocks.toastInfo.mockClear()
  })

  it('keeps user edits when parent rerenders with equal content (new reference)', () => {
    const { rerender } = render(
      <GeminiSettingsCard defaultValues={{ ...geminiDefaults }} />
    )

    fireEvent.change(screen.getByDisplayValue('0.6'), {
      target: { value: '0.5' },
    })
    expect(screen.getByDisplayValue('0.5')).toBeTruthy()

    rerender(<GeminiSettingsCard defaultValues={{ ...geminiDefaults }} />)
    expect(screen.getByDisplayValue('0.5')).toBeTruthy()
  })

  it('shows a visible hint instead of silently skipping when nothing changed', async () => {
    const { container } = render(
      <GeminiSettingsCard defaultValues={{ ...geminiDefaults }} />
    )

    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(mocks.toastInfo).toHaveBeenCalledTimes(1))
    expect(mocks.mutateAsync).not.toHaveBeenCalled()
  })
})
