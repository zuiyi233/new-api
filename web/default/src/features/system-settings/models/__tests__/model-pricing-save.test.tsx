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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterAll, afterEach, beforeAll, describe, expect, test } from 'vitest'
import { createRef } from 'react'

import {
  ModelPricingEditorPanel,
  type ModelPricingEditorPanelHandle,
} from '@/features/system-settings/models/model-pricing-sheet'
import {
  ModelRatioVisualEditor,
  type ModelRatioVisualEditorHandle,
} from '@/features/system-settings/models/model-ratio-visual-editor'
import { RatioSettingsCard } from '@/features/system-settings/models/ratio-settings-card'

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

    const stillThere = screen.getAllByRole('textbox').find((element) =>
      (element as HTMLTextAreaElement).value.includes('"a"')
    )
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
    render(<ModelRatioVisualEditor ref={ref} {...props} />)
  }

  test('is a successful no-op when no editor is open', async () => {
    const ref = createRef<ModelRatioVisualEditorHandle>()
    renderVisualEditor(ref)

    let result!: Awaited<ReturnType<ModelRatioVisualEditorHandle['commitOpenEditor']>>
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

    let result!: Awaited<ReturnType<ModelRatioVisualEditorHandle['commitOpenEditor']>>
    await act(async () => {
      result = await ref.current!.commitOpenEditor()
    })
    expect(result.ok).toBe(false)
    if (!result.ok) expect(result.reason.length).toBeGreaterThan(0)
  })
})