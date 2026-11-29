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
*/
// LOCAL-ADAPT: 19-模型定价保存首次失败bug审查.md §6.2 前端回归契约。
// ① ratio-settings-card 的 reset 只在序列化内容真正变化时触发，父级重渲染
//    （props 引用变、内容不变）不得回滚用户输入；
// ② commitDraft / commitOpenEditor 在任何校验失败分支返回 { ok:false, reason },
//    不再静默返回 null/false。
// @vitest-environment jsdom
import { createRef } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import '@/i18n/config'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  test,
  vi,
} from 'vitest'
import { api } from '@/lib/api'
import {
  ModelPricingEditorPanel,
  type ModelPricingEditorPanelHandle,
} from '@/features/system-settings/models/model-pricing-sheet'
import {
  ModelRatioVisualEditor,
  type ModelRatioVisualEditorHandle,
} from '@/features/system-settings/models/model-ratio-visual-editor'
import { type ModelPricingIssue } from '@/features/system-settings/models/pricing-issues'
import {
  RatioSettingsCard,
  RatioSettingsCard as RatioSettingsCardForReview,
} from '@/features/system-settings/models/ratio-settings-card'

// LOCAL-ADAPT: vi.mocked is missing from the bun test runner, which the repo
// runs by default (package.json test script); the values are already mocks.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type MockArgs = any[]
type MockedApi<T> = T & {
  mockReturnValue: (v: unknown) => void
  mockReset: () => void
  mockResolvedValue: (v: unknown) => void
  mockImplementation: (f: (...args: MockArgs) => unknown) => void
}
function mocked<T>(value: T) {
  return value as MockedApi<T>
}

vi.mock('@/lib/api', () => ({
  api: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    patch: vi.fn(),
    delete: vi.fn(),
  },
}))

const originalGetAnimations = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'getAnimations'
)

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

beforeAll(() => {
  installDomPolyfills()
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
})

afterAll(() => {
  if (originalGetAnimations) {
    Object.defineProperty(
      HTMLElement.prototype,
      'getAnimations',
      originalGetAnimations
    )
    return
  }
  Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
})

const queryClients: QueryClient[] = []

function createQueryClient(): QueryClient {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  queryClients.push(queryClient)
  return queryClient
}

afterEach(() => {
  cleanup()
  queryClients.splice(0).forEach((client) => client.clear())
  window.localStorage.clear()
})

const modelDefaults = {
  ModelPrice: '{}',
  ModelRatio: '{"a": 1}',
  CacheRatio: '{}',
  CreateCacheRatio: '{}',
  CompletionRatio: '{}',
  ImageRatio: '{}',
  AudioRatio: '{}',
  AudioCompletionRatio: '{}',
  ExposeRatioEnabled: false,
  BillingMode: '{}',
  BillingExpr: '{}',
}

const groupDefaults = {
  GroupRatio: '{}',
  TopupGroupRatio: '{}',
  UserUsableGroups: '[]',
  GroupGroupRatio: '{}',
  AutoGroups: '[]',
  DefaultUseAutoGroup: false,
  GroupSpecialUsableGroup: '[]',
}

async function commitDraft(
  ref: React.RefObject<ModelPricingEditorPanelHandle | null>
) {
  let result!: Awaited<ReturnType<ModelPricingEditorPanelHandle['commitDraft']>>
  await act(async () => {
    result = await ref.current!.commitDraft()
  })
  return result
}

describe('RatioSettingsCard form reset gating', () => {
  function renderCard() {
    const client = createQueryClient()
    const utils = render(
      <QueryClientProvider client={client}>
        <RatioSettingsCard
          modelDefaults={{ ...modelDefaults }}
          groupDefaults={groupDefaults}
          toolPricesDefault='{}'
          visibleTabs={['models']}
        />
      </QueryClientProvider>
    )
    return {
      ...utils,
      rerenderWithDefaults(nextDefaults: typeof modelDefaults) {
        utils.rerender(
          <QueryClientProvider client={client}>
            <RatioSettingsCard
              modelDefaults={{ ...nextDefaults }}
              groupDefaults={groupDefaults}
              toolPricesDefault='{}'
              visibleTabs={['models']}
            />
          </QueryClientProvider>
        )
      },
    }
  }

  test('a parent re-render with unchanged modelDefaults content does not roll back user input', async () => {
    const { rerenderWithDefaults } = renderCard()

    // Switch the model ratio form to JSON mode so user edits land in the outer
    // form (visual mode keeps drafts in editor-local state).
    fireEvent.click(screen.getByRole('button', { name: 'Switch to JSON' }))

    const textareas = screen.getAllByRole('textbox')
    const ratioTextarea = textareas.find((element) =>
      (element as HTMLTextAreaElement).value.includes('"a"')
    )
    if (!ratioTextarea) throw new Error('ModelRatio textarea not found')

    const typed = '{"a": 2}'
    fireEvent.change(ratioTextarea, { target: { value: typed } })
    expect((ratioTextarea as HTMLTextAreaElement).value).toBe(typed)

    // Simulate the parent re-rendering after a refetch: a brand-new
    // modelDefaults object with identical content must NOT reset the form.
    await act(async () => {
      rerenderWithDefaults(modelDefaults)
    })

    const stillThere = screen
      .getAllByRole('textbox')
      .find((element) => (element as HTMLTextAreaElement).value.includes('"a"'))
    expect((stillThere as HTMLTextAreaElement | undefined)?.value).toBe(typed)
  })
})

describe('ModelPricingEditorPanel commitDraft failure reporting', () => {
  test('returns a concrete reason (not null) when the inner form fails validation', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    // Add mode: the model name is empty, so form.trigger() must fail.
    render(<ModelPricingEditorPanel ref={ref} editData={null} />)

    const result = await commitDraft(ref)
    expect(result.ok).toBe(false)
    if (!result.ok) expect(result.reason.length).toBeGreaterThan(0)
  })

  test('returns a concrete reason when dependent lane prices are inconsistent', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    // Audio output price is set but audio input price is missing -> the
    // "Audio output price requires an audio input price" rule must fire.
    render(
      <ModelPricingEditorPanel
        ref={ref}
        editData={{
          name: 'audio-model',
          audioCompletionRatio: '30',
          billingMode: 'per-token',
        }}
      />
    )

    const result = await commitDraft(ref)
    expect(result.ok).toBe(false)
    if (!result.ok) {
      expect(result.reason).toContain('Audio output price')
    }
  })

  test('returns a concrete reason when a pricing amount input is invalid', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    // A non-finite fixed price marks the per-request amount input invalid,
    // so the reportValidity guard must surface a reason instead of returning
    // null silently.
    render(
      <ModelPricingEditorPanel
        ref={ref}
        editData={{
          name: 'nan-model',
          price: 'NaN',
          billingMode: 'per-request',
        }}
      />
    )

    const result = await commitDraft(ref)
    expect(result.ok).toBe(false)
    if (!result.ok) expect(result.reason.length).toBeGreaterThan(0)
  })

  test('commits successfully when the draft is valid', async () => {
    const ref = createRef<ModelPricingEditorPanelHandle>()
    render(
      <ModelPricingEditorPanel
        ref={ref}
        editData={{ name: 'valid-model', ratio: '2', billingMode: 'per-token' }}
      />
    )

    const result = await commitDraft(ref)
    expect(result.ok).toBe(true)
    if (result.ok) expect(result.data.name).toBe('valid-model')
  })
})

describe('ModelRatioVisualEditor commitOpenEditor failure reporting', () => {
  function renderVisualEditor(
    ref: React.RefObject<ModelRatioVisualEditorHandle | null>
  ) {
    const emptyMap = '{}'
    const props = {
      savedModelPrice: emptyMap,
      savedModelRatio: '{"a": 1}',
      savedCacheRatio: emptyMap,
      savedCreateCacheRatio: emptyMap,
      savedCompletionRatio: emptyMap,
      savedImageRatio: emptyMap,
      savedAudioRatio: emptyMap,
      savedAudioCompletionRatio: emptyMap,
      savedBillingMode: emptyMap,
      savedBillingExpr: emptyMap,
      modelPrice: emptyMap,
      modelRatio: '{"a": 1}',
      cacheRatio: emptyMap,
      createCacheRatio: emptyMap,
      completionRatio: emptyMap,
      imageRatio: emptyMap,
      audioRatio: emptyMap,
      audioCompletionRatio: emptyMap,
      billingMode: emptyMap,
      billingExpr: emptyMap,
      onChange: () => undefined,
      onSave: async () => undefined,
      isSaving: false,
      filterMode: 'all' as const,
    }
    const client = createQueryClient()
    render(
      <QueryClientProvider client={client}>
        <ModelRatioVisualEditor ref={ref} {...props} />
      </QueryClientProvider>
    )
  }

  test('is a successful no-op when no editor is open', async () => {
    const ref = createRef<ModelRatioVisualEditorHandle>()
    renderVisualEditor(ref)

    let result!: Awaited<
      ReturnType<ModelRatioVisualEditorHandle['commitOpenEditor']>
    >
    await act(async () => {
      result = await ref.current!.commitOpenEditor()
    })
    expect(result).toEqual({ ok: true })
  })

  test('surfaces the draft failure reason instead of silently aborting', async () => {
    const ref = createRef<ModelRatioVisualEditorHandle>()
    renderVisualEditor(ref)

    // Open the add-model editor, whose empty name fails draft validation.
    fireEvent.click(screen.getAllByRole('button', { name: 'Add model' })[0])

    let result!: Awaited<
      ReturnType<ModelRatioVisualEditorHandle['commitOpenEditor']>
    >
    await act(async () => {
      result = await ref.current!.commitOpenEditor()
    })
    expect(result.ok).toBe(false)
    if (!result.ok) expect(result.reason.length).toBeGreaterThan(0)
  })
})

describe('model price review before saving', () => {
  beforeEach(() => {
    mocked(api.put).mockReset()
    mocked(api.put).mockResolvedValue({
      data: { success: true, message: '' },
    } as never)
  })

  function renderCard() {
    const client = createQueryClient()
    render(
      <QueryClientProvider client={client}>
        <RatioSettingsCardForReview
          modelDefaults={{ ...modelDefaults }}
          groupDefaults={groupDefaults}
          toolPricesDefault='{}'
          visibleTabs={['models']}
        />
      </QueryClientProvider>
    )
  }

  async function typeRatio(value: string) {
    fireEvent.click(screen.getByRole('button', { name: 'Switch to JSON' }))
    const textarea = screen
      .getAllByRole('textbox')
      .find((element) => (element as HTMLTextAreaElement).value.includes('"a"'))
    if (!textarea) throw new Error('ModelRatio textarea not found')
    fireEvent.change(textarea, { target: { value } })
  }

  test('shows the per-model diff and writes nothing when cancelled', async () => {
    renderCard()
    await typeRatio('{"a": 2}')

    fireEvent.click(screen.getByRole('button', { name: 'Save model prices' }))

    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('Confirm price changes')).toBeTruthy()
    expect(within(dialog).getByText(/unsaved price changes/)).toBeTruthy()
    expect(within(dialog).getByText('a')).toBeTruthy()
    expect(within(dialog).getByText(/Saved price/)).toBeTruthy()
    expect(within(dialog).getByText(/Price after saving/)).toBeTruthy()
    expect(api.put).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(api.put).not.toHaveBeenCalled()
  })

  test('writes the changed price only after confirmation', async () => {
    renderCard()
    await typeRatio('{"a": 2}')

    fireEvent.click(screen.getByRole('button', { name: 'Save model prices' }))
    const dialog = await screen.findByRole('alertdialog')
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Confirm and save' })
    )

    await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1))
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key: 'ModelRatio',
      value: '{"a":2}',
    })
  })
})

describe('model price attention guidance', () => {
  beforeEach(() => {
    mocked(api.get).mockReset()
  })

  // One mock serves both page GETs: the served-model list and the plugin
  // pricing issues.
  function mockGet(routes: {
    enabled?: string[]
    issues?: ModelPricingIssue[]
  }) {
    mocked(api.get).mockImplementation((url) =>
      Promise.resolve({
        data:
          url === '/api/option/model_pricing/issues'
            ? { success: true, data: routes.issues ?? [] }
            : { success: true, data: routes.enabled ?? [] },
      } as never)
    )
  }

  test('counts served models without a usable price and links to the unset tab', async () => {
    mockGet({ enabled: ['ghost-model'] })
    const client = createQueryClient()
    render(
      <QueryClientProvider client={client}>
        <RatioSettingsCardForReview
          modelDefaults={{ ...modelDefaults }}
          groupDefaults={groupDefaults}
          toolPricesDefault='{}'
          visibleTabs={['models', 'unset-models']}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Models needing price updates: 1')
    ).toBeTruthy()
    expect(screen.getByText('ghost-model: Unset price')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Review prices' }))

    expect(
      await screen.findByRole('button', { name: 'Show all models' })
    ).toBeTruthy()
  })

  test('counts saved rows that set a fixed price together with ratios', async () => {
    mockGet({ enabled: ['ghost-model'] })
    const client = createQueryClient()
    render(
      <QueryClientProvider client={client}>
        <RatioSettingsCardForReview
          modelDefaults={{
            ...modelDefaults,
            ModelPrice: '{"priced": 0.02}',
            ModelRatio: '{"priced": 1}',
          }}
          groupDefaults={groupDefaults}
          toolPricesDefault='{}'
          visibleTabs={['models']}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText('Models needing price updates: 2')
    ).toBeTruthy()
    expect(screen.getByText('priced: Price needs attention')).toBeTruthy()
  })

  test('lists the task prices a plugin cannot charge', async () => {
    mockGet({
      issues: [
        {
          model_name: 'gpt-image-1',
          plugin_key: 'dall-e',
          plugin_name: 'DALL-E',
          reason: 'stale',
        },
        {
          model_name: 'gpt-image-1',
          plugin_key: 'flux',
          plugin_name: 'Flux',
          reason: 'stale',
        },
        {
          model_name: 'video-x',
          plugin_key: 'kling',
          plugin_name: 'Kling',
          reason: 'unconfigured',
        },
      ],
    })
    const client = createQueryClient()
    render(
      <QueryClientProvider client={client}>
        <RatioSettingsCardForReview
          modelDefaults={{ ...modelDefaults }}
          groupDefaults={groupDefaults}
          toolPricesDefault='{}'
          visibleTabs={['models']}
        />
      </QueryClientProvider>
    )

    // Two models, however many plugins report each of them.
    expect(
      await screen.findByText('Models needing price updates: 2')
    ).toBeTruthy()
    expect(
      screen.getByText('gpt-image-1: The plugin no longer offers this model')
    ).toBeTruthy()
    expect(screen.getByText('video-x: No price set')).toBeTruthy()
  })

  test('marks an issued model in the price table and offers the price status filter', async () => {
    mockGet({
      issues: [
        {
          model_name: 'a',
          plugin_key: 'kling',
          plugin_name: 'Kling',
          reason: 'incompatible',
        },
      ],
    })
    const client = createQueryClient()
    render(
      <QueryClientProvider client={client}>
        <RatioSettingsCardForReview
          modelDefaults={{ ...modelDefaults }}
          groupDefaults={groupDefaults}
          toolPricesDefault='{}'
          visibleTabs={['models']}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText(
        'Kling: The price uses usage the plugin no longer provides'
      )
    ).toBeTruthy()
    expect(screen.getByText('Price needs attention')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Price status' })).toBeTruthy()
  })
})
