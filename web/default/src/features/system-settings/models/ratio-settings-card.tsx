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
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import * as z from 'zod'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { toIntlLocale } from '@/i18n/languages'
import { AlertTriangle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatNumber } from '@/lib/format'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { getEnabledModels } from '@/features/channels/api'
import { resetModelRatios } from '../api'
import { SettingsPageTitleStatusPortal } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import { GroupRatioForm } from './group-ratio-form'
import {
  buildModelSnapshots,
  buildPriceChangeRows,
  getModeLabel,
  getPriceSummary,
  isBasePricingUnset,
  type ModelPricingSnapshotInput,
  type ModelRow,
} from './model-pricing-snapshots'
import { ModelRatioForm } from './model-ratio-form'
import { PRICING_ISSUE_REASONS, useModelPricingIssues } from './pricing-issues'
import { ToolPriceSettings } from './tool-price-settings'
import { UpstreamRatioSync } from './upstream-ratio-sync'
import {
  formatJsonForTextarea,
  type JsonValidationError,
  normalizeJsonString,
  validateJsonString,
} from './utils'

type Translate = (key: string, options?: Record<string, unknown>) => string

function formatJsonValidationError(
  t: Translate,
  error?: JsonValidationError,
  fallback = 'Invalid JSON'
) {
  if (!error) return t(fallback)

  if (error.type === 'required') return t('Value is required')
  if (error.type === 'structure') {
    return t(
      fallback === 'Invalid JSON' ? 'JSON structure is invalid' : fallback
    )
  }

  let locationMessage: string
  if (error.line && error.column) {
    locationMessage = t(
      'JSON is invalid at line {{line}}, column {{column}}.',
      {
        line: error.line,
        column: error.column,
      }
    )
  } else if (error.position !== undefined) {
    locationMessage = t('JSON is invalid at position {{position}}.', {
      position: error.position,
    })
  } else {
    locationMessage = t('JSON is invalid. Please check the syntax.')
  }

  const parts = [locationMessage]

  if (error.missingCommaLine) {
    parts.push(
      t('Check line {{line}} for a missing comma.', {
        line: error.missingCommaLine,
      })
    )
  }

  return parts.join(' ')
}

function createJsonStringField(
  t: Translate,
  options?: Parameters<typeof validateJsonString>[1]
) {
  return z.string().superRefine((value, ctx) => {
    const result = validateJsonString(value, options)
    if (!result.valid) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message: formatJsonValidationError(t, result.error, result.message),
      })
    }
  })
}

const createModelSchema = (t: Translate) =>
  z.object({
    ModelPrice: createJsonStringField(t),
    ModelRatio: createJsonStringField(t),
    CacheRatio: createJsonStringField(t),
    CreateCacheRatio: createJsonStringField(t),
    CompletionRatio: createJsonStringField(t),
    ImageRatio: createJsonStringField(t),
    AudioRatio: createJsonStringField(t),
    AudioCompletionRatio: createJsonStringField(t),
    ExposeRatioEnabled: z.boolean(),
    BillingMode: createJsonStringField(t),
    BillingExpr: createJsonStringField(t),
  })

const createGroupSchema = (t: Translate) =>
  z.object({
    GroupRatio: createJsonStringField(t),
    TopupGroupRatio: createJsonStringField(t),
    UserUsableGroups: createJsonStringField(t),
    GroupGroupRatio: createJsonStringField(t),
    AutoGroups: createJsonStringField(t, {
      predicate: (parsed) =>
        Array.isArray(parsed) &&
        parsed.every((item) => typeof item === 'string'),
      predicateMessage: 'Expected a JSON array of group identifiers',
    }),
    DefaultUseAutoGroup: z.boolean(),
    GroupSpecialUsableGroup: createJsonStringField(t),
  })

type ModelFormValues = z.infer<ReturnType<typeof createModelSchema>>
type GroupFormValues = z.infer<ReturnType<typeof createGroupSchema>>
type RatioTabId =
  | 'models'
  | 'unset-models'
  | 'groups'
  | 'tool-prices'
  | 'upstream-sync'

type RatioSettingsCardProps = {
  modelDefaults: ModelFormValues
  groupDefaults: GroupFormValues
  toolPricesDefault: string
  titleKey?: string
  visibleTabs?: RatioTabId[]
}

function normalizeModelDefaults(modelDefaults: ModelFormValues) {
  return {
    ModelPrice: normalizeJsonString(modelDefaults.ModelPrice),
    ModelRatio: normalizeJsonString(modelDefaults.ModelRatio),
    CacheRatio: normalizeJsonString(modelDefaults.CacheRatio),
    CreateCacheRatio: normalizeJsonString(modelDefaults.CreateCacheRatio),
    CompletionRatio: normalizeJsonString(modelDefaults.CompletionRatio),
    ImageRatio: normalizeJsonString(modelDefaults.ImageRatio),
    AudioRatio: normalizeJsonString(modelDefaults.AudioRatio),
    AudioCompletionRatio: normalizeJsonString(
      modelDefaults.AudioCompletionRatio
    ),
    ExposeRatioEnabled: modelDefaults.ExposeRatioEnabled,
    BillingMode: normalizeJsonString(modelDefaults.BillingMode),
    BillingExpr: normalizeJsonString(modelDefaults.BillingExpr),
  }
}

type ModelNormalizedValues = ReturnType<typeof normalizeModelDefaults>

const PRICE_ATTENTION_PREVIEW = 5

function toSnapshotInput(
  values: ModelNormalizedValues
): ModelPricingSnapshotInput {
  return {
    modelPrice: values.ModelPrice,
    modelRatio: values.ModelRatio,
    cacheRatio: values.CacheRatio,
    createCacheRatio: values.CreateCacheRatio,
    completionRatio: values.CompletionRatio,
    imageRatio: values.ImageRatio,
    audioRatio: values.AudioRatio,
    audioCompletionRatio: values.AudioCompletionRatio,
    billingMode: values.BillingMode,
    billingExpr: values.BillingExpr,
  }
}

/** Form values to the normalized (sorted JSON) shape that is submitted. */
function normalizeModelValues(values: ModelFormValues): ModelNormalizedValues {
  return {
    ModelPrice: normalizeJsonString(values.ModelPrice),
    ModelRatio: normalizeJsonString(values.ModelRatio),
    CacheRatio: normalizeJsonString(values.CacheRatio),
    CreateCacheRatio: normalizeJsonString(values.CreateCacheRatio),
    CompletionRatio: normalizeJsonString(values.CompletionRatio),
    ImageRatio: normalizeJsonString(values.ImageRatio),
    AudioRatio: normalizeJsonString(values.AudioRatio),
    AudioCompletionRatio: normalizeJsonString(values.AudioCompletionRatio),
    ExposeRatioEnabled: values.ExposeRatioEnabled,
    BillingMode: normalizeJsonString(values.BillingMode),
    BillingExpr: normalizeJsonString(values.BillingExpr),
  }
}

function changedModelKeys(
  draft: ModelNormalizedValues,
  saved: ModelNormalizedValues
): Array<keyof ModelNormalizedValues> {
  return (Object.keys(draft) as Array<keyof ModelNormalizedValues>).filter(
    (key) => draft[key] !== saved[key]
  )
}

export function RatioSettingsCard({
  modelDefaults,
  groupDefaults,
  toolPricesDefault,
  titleKey = 'Pricing Ratios',
  visibleTabs = ['models', 'groups', 'tool-prices', 'upstream-sync'],
}: RatioSettingsCardProps) {
  const { t, i18n } = useTranslation()
  const updateOption = useUpdateOption()
  const queryClient = useQueryClient()
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [activeTab, setActiveTab] = useState<RatioTabId>(
    visibleTabs[0] ?? 'models'
  )
  const [pendingPriceSave, setPendingPriceSave] = useState<{
    normalized: ModelNormalizedValues
    updates: Array<keyof ModelNormalizedValues>
    rows: ModelRow[]
  } | null>(null)

  const resetMutation = useMutation({
    mutationFn: resetModelRatios,
    onSuccess: (data) => {
      if (data.success) {
        toast.success(t('Model prices reset successfully'))
        queryClient.invalidateQueries({ queryKey: ['system-options'] })
        setConfirmOpen(false)
      } else {
        toast.error(data.message || t('Failed to reset model ratios'))
      }
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to reset model ratios'))
    },
  })

  const initialModelNormalizedDefaults = useMemo(
    () => normalizeModelDefaults(modelDefaults),
    [modelDefaults]
  )
  const modelNormalizedDefaults = useRef(initialModelNormalizedDefaults)
  const [savedModelValues, setSavedModelValues] = useState(
    initialModelNormalizedDefaults
  )
  const serializedModelDefaultsRef = useRef(
    JSON.stringify(initialModelNormalizedDefaults)
  )

  const initialGroupNormalizedDefaults = useMemo(
    () => ({
      GroupRatio: normalizeJsonString(groupDefaults.GroupRatio),
      TopupGroupRatio: normalizeJsonString(groupDefaults.TopupGroupRatio),
      UserUsableGroups: normalizeJsonString(groupDefaults.UserUsableGroups),
      GroupGroupRatio: normalizeJsonString(groupDefaults.GroupGroupRatio),
      AutoGroups: normalizeJsonString(groupDefaults.AutoGroups),
      DefaultUseAutoGroup: groupDefaults.DefaultUseAutoGroup,
      GroupSpecialUsableGroup: normalizeJsonString(
        groupDefaults.GroupSpecialUsableGroup
      ),
    }),
    [groupDefaults]
  )
  const groupNormalizedDefaults = useRef(initialGroupNormalizedDefaults)
  const serializedGroupDefaultsRef = useRef(
    JSON.stringify(initialGroupNormalizedDefaults)
  )
  const modelSchema = useMemo(() => createModelSchema(t), [t])
  const groupSchema = useMemo(() => createGroupSchema(t), [t])

  const modelForm = useForm<ModelFormValues>({
    resolver: zodResolver(modelSchema),
    mode: 'onChange',
    defaultValues: {
      ...modelDefaults,
      ModelPrice: formatJsonForTextarea(modelDefaults.ModelPrice),
      ModelRatio: formatJsonForTextarea(modelDefaults.ModelRatio),
      CacheRatio: formatJsonForTextarea(modelDefaults.CacheRatio),
      CreateCacheRatio: formatJsonForTextarea(modelDefaults.CreateCacheRatio),
      CompletionRatio: formatJsonForTextarea(modelDefaults.CompletionRatio),
      ImageRatio: formatJsonForTextarea(modelDefaults.ImageRatio),
      AudioRatio: formatJsonForTextarea(modelDefaults.AudioRatio),
      AudioCompletionRatio: formatJsonForTextarea(
        modelDefaults.AudioCompletionRatio
      ),
      BillingMode: formatJsonForTextarea(modelDefaults.BillingMode),
      BillingExpr: formatJsonForTextarea(modelDefaults.BillingExpr),
    },
  })

  const groupForm = useForm<GroupFormValues>({
    resolver: zodResolver(groupSchema),
    mode: 'onChange',
    defaultValues: {
      ...groupDefaults,
      GroupRatio: formatJsonForTextarea(groupDefaults.GroupRatio),
      TopupGroupRatio: formatJsonForTextarea(groupDefaults.TopupGroupRatio),
      UserUsableGroups: formatJsonForTextarea(groupDefaults.UserUsableGroups),
      GroupGroupRatio: formatJsonForTextarea(groupDefaults.GroupGroupRatio),
      AutoGroups: formatJsonForTextarea(groupDefaults.AutoGroups),
      GroupSpecialUsableGroup: formatJsonForTextarea(
        groupDefaults.GroupSpecialUsableGroup
      ),
    },
  })

  useEffect(() => {
    // Refresh the form only when the incoming defaults' *content* actually
    // changed (serialized comparison, same pattern as use-settings-form.ts).
    // The parent recreates the modelDefaults object on every render (e.g.
    // after a system-options refetch), and resetting on mere reference change
    // silently rolled back in-progress edits, which made the first save a
    // no-op ("No model price changes to save").
    const serialized = JSON.stringify(initialModelNormalizedDefaults)
    if (serialized === serializedModelDefaultsRef.current) return

    serializedModelDefaultsRef.current = serialized
    modelNormalizedDefaults.current = initialModelNormalizedDefaults
    setSavedModelValues(initialModelNormalizedDefaults)

    modelForm.reset({
      ...modelDefaults,
      ModelPrice: formatJsonForTextarea(modelDefaults.ModelPrice),
      ModelRatio: formatJsonForTextarea(modelDefaults.ModelRatio),
      CacheRatio: formatJsonForTextarea(modelDefaults.CacheRatio),
      CreateCacheRatio: formatJsonForTextarea(modelDefaults.CreateCacheRatio),
      CompletionRatio: formatJsonForTextarea(modelDefaults.CompletionRatio),
      ImageRatio: formatJsonForTextarea(modelDefaults.ImageRatio),
      AudioRatio: formatJsonForTextarea(modelDefaults.AudioRatio),
      AudioCompletionRatio: formatJsonForTextarea(
        modelDefaults.AudioCompletionRatio
      ),
      BillingMode: formatJsonForTextarea(modelDefaults.BillingMode),
      BillingExpr: formatJsonForTextarea(modelDefaults.BillingExpr),
    })
  }, [initialModelNormalizedDefaults, modelDefaults, modelForm])

  useEffect(() => {
    // Serialization gate mirroring the model tab: the parent recreates the
    // groupDefaults object on every render, and resetting on a mere reference
    // change used to silently roll back in-progress group edits (same bug
    // class as the model tab above).
    const serialized = JSON.stringify(initialGroupNormalizedDefaults)
    if (serialized === serializedGroupDefaultsRef.current) return

    serializedGroupDefaultsRef.current = serialized
    groupNormalizedDefaults.current = initialGroupNormalizedDefaults

    groupForm.reset({
      ...groupDefaults,
      GroupRatio: formatJsonForTextarea(groupDefaults.GroupRatio),
      TopupGroupRatio: formatJsonForTextarea(groupDefaults.TopupGroupRatio),
      UserUsableGroups: formatJsonForTextarea(groupDefaults.UserUsableGroups),
      GroupGroupRatio: formatJsonForTextarea(groupDefaults.GroupGroupRatio),
      AutoGroups: formatJsonForTextarea(groupDefaults.AutoGroups),
      GroupSpecialUsableGroup: formatJsonForTextarea(
        groupDefaults.GroupSpecialUsableGroup
      ),
    })
  }, [initialGroupNormalizedDefaults, groupDefaults, groupForm])

  // Models an enabled channel serves, for the price attention summary.
  const enabledModelsQuery = useQuery({
    queryKey: ['enabled-models'],
    queryFn: getEnabledModels,
  })
  const pricingIssuesQuery = useModelPricingIssues()

  const savedModelSnapshots = useMemo(
    () => buildModelSnapshots(toSnapshotInput(savedModelValues)),
    [savedModelValues]
  )

  // Models that need pricing work: task prices a plugin cannot charge, served
  // models without a usable price, and saved rows carrying both a fixed price
  // and ratios. One entry per model, however many reasons it collected.
  const priceAttention = useMemo(() => {
    const savedByName = new Map(
      savedModelSnapshots.map((row) => [row.name, row])
    )
    const reasonsByName = new Map<string, Set<string>>()
    const addReason = (name: string, reason: string) => {
      const reasons = reasonsByName.get(name) ?? new Set<string>()
      reasons.add(reason)
      reasonsByName.set(name, reasons)
    }
    const pluginIssueModels = new Set<string>()
    for (const issue of pricingIssuesQuery.data ?? []) {
      pluginIssueModels.add(issue.model_name)
      addReason(issue.model_name, PRICING_ISSUE_REASONS[issue.reason])
    }
    for (const name of enabledModelsQuery.data?.data ?? []) {
      // A plugin issue already says why this model has no usable price.
      if (
        !pluginIssueModels.has(name) &&
        isBasePricingUnset(savedByName.get(name))
      ) {
        addReason(name, 'Unset price')
      }
    }
    for (const row of savedModelSnapshots) {
      if (row.hasConflict) addReason(row.name, 'Price needs attention')
    }
    return [...reasonsByName]
      .map(([name, reasons]) => ({ name, reasons: [...reasons] }))
      .sort((a, b) => a.name.localeCompare(b.name))
  }, [enabledModelsQuery.data, pricingIssuesQuery.data, savedModelSnapshots])

  const commitModelRatios = useCallback(
    async (
      normalized: ModelNormalizedValues,
      updates: Array<keyof ModelNormalizedValues>
    ): Promise<boolean> => {
      const apiKeyMap: Record<string, string> = {
        BillingMode: 'billing_setting.billing_mode',
        BillingExpr: 'billing_setting.billing_expr',
      }

      // Per-key PUTs (no bulk option endpoint exists server-side). A failure
      // aborts immediately: remaining keys are NOT submitted (no silent
      // half-save) and the baseline is left untouched so the whole update set
      // can be retried. The mutation's onError handler surfaces the specific
      // message via toast.
      for (const key of updates) {
        const apiKey = apiKeyMap[key as string] || (key as string)
        try {
          await updateOption.mutateAsync({
            key: apiKey,
            value: normalized[key],
          })
        } catch {
          return false
        }
      }

      modelNormalizedDefaults.current = normalized
      setSavedModelValues(normalized)
      return true
    },
    [updateOption]
  )

  // Nothing is written until the reviewer confirms the per-model diff.
  const saveModelRatios = useCallback(
    async (values: ModelFormValues) => {
      const normalized = normalizeModelValues(values)
      // Diff against the last-known saved baseline. `values` is the outer form
      // after the visual draft was written back, so a genuine first-click
      // change always produces a diff here; the baseline is only refreshed on
      // real content change or after a successful save (see reset effect), so
      // the diff can no longer be emptied by a rolled-back form.
      const updates = changedModelKeys(
        normalized,
        modelNormalizedDefaults.current
      )

      if (updates.length === 0) {
        toast.info(t('No model price changes to save'))
        return
      }

      setPendingPriceSave({
        normalized,
        updates,
        rows: buildPriceChangeRows(
          buildModelSnapshots(toSnapshotInput(modelNormalizedDefaults.current)),
          buildModelSnapshots(toSnapshotInput(normalized))
        ),
      })
    },
    [t]
  )

  const handleConfirmPriceSave = useCallback(async () => {
    if (!pendingPriceSave) return
    const ok = await commitModelRatios(
      pendingPriceSave.normalized,
      pendingPriceSave.updates
    )
    if (ok) setPendingPriceSave(null)
  }, [commitModelRatios, pendingPriceSave])

  const saveGroupRatios = useCallback(
    async (values: GroupFormValues) => {
      const normalized = {
        GroupRatio: normalizeJsonString(values.GroupRatio),
        TopupGroupRatio: normalizeJsonString(values.TopupGroupRatio),
        UserUsableGroups: normalizeJsonString(values.UserUsableGroups),
        GroupGroupRatio: normalizeJsonString(values.GroupGroupRatio),
        AutoGroups: normalizeJsonString(values.AutoGroups),
        DefaultUseAutoGroup: values.DefaultUseAutoGroup,
        GroupSpecialUsableGroup: normalizeJsonString(
          values.GroupSpecialUsableGroup
        ),
      }

      // Map form field names to API keys (most are 1:1, except GroupSpecialUsableGroup)
      const apiKeyMap: Record<string, string> = {
        GroupSpecialUsableGroup:
          'group_ratio_setting.group_special_usable_group',
      }

      const updates = (
        Object.keys(normalized) as Array<keyof typeof normalized>
      ).filter(
        (key) => normalized[key] !== groupNormalizedDefaults.current[key]
      )

      if (updates.length === 0) {
        toast.info(t('No changes to save'))
        return
      }

      // A failure aborts immediately and leaves the baseline untouched so the
      // whole set can be retried; the mutation's onError surfaces the message.
      for (const key of updates) {
        const apiKey = apiKeyMap[key] || key
        await updateOption.mutateAsync({ key: apiKey, value: normalized[key] })
      }

      // Move the save baseline forward so a follow-up identical submit shows
      // the "no changes" hint instead of re-sending the same values.
      groupNormalizedDefaults.current = normalized
    },
    [t, updateOption]
  )

  const handleResetRatios = useCallback(() => {
    setConfirmOpen(true)
  }, [])

  const { mutate: resetMutate } = resetMutation
  const handleConfirmReset = useCallback(() => {
    resetMutate()
  }, [resetMutate])

  const tabLabels: Record<RatioTabId, string> = {
    models: 'Model prices',
    'unset-models': 'Unset price models',
    groups: 'Group ratios',
    'tool-prices': 'Tool prices',
    'upstream-sync': 'Upstream price sync',
  }
  const tabsGridClass =
    {
      1: 'grid-cols-1',
      2: 'grid-cols-2',
      3: 'grid-cols-3',
      4: 'grid-cols-4',
      5: 'grid-cols-5',
    }[visibleTabs.length] ?? 'grid-cols-4'
  const defaultTab = visibleTabs[0] ?? 'models'

  const renderPriceAttention = (tab: RatioTabId) => {
    if (priceAttention.length === 0) return null
    const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
    const preview = priceAttention.slice(0, PRICE_ATTENTION_PREVIEW)
    const hiddenCount = priceAttention.length - preview.length
    const title = t('Pricing changes needed')

    return (
      <Alert
        role='status'
        aria-label={t('Price needs attention')}
        className='border-warning/40 bg-warning/5'
      >
        <AlertTriangle aria-hidden='true' className='text-warning' />
        <AlertTitle>
          {t('Models needing price updates: {{modelCount}}', {
            modelCount: formatNumber(priceAttention.length, locale),
          })}
        </AlertTitle>
        <AlertDescription className='flex min-w-0 flex-col gap-3'>
          <p className='min-w-0'>
            {t(
              'These models have no usable price, set a fixed price together with ratios, or have a task price a plugin cannot charge. Select a model to fix it.'
            )}
          </p>
          <div className='flex min-w-0 flex-col gap-1'>
            <p className='text-foreground font-medium'>{title}</p>
            <ul
              aria-label={title}
              className='flex min-w-0 flex-col gap-1 [overflow-wrap:anywhere]'
            >
              {preview.map((item) => (
                <li key={item.name}>
                  {t('{{name}}: {{reason}}', {
                    name: item.name,
                    reason: item.reasons.map((reason) => t(reason)).join(' · '),
                  })}
                </li>
              ))}
            </ul>
            {hiddenCount > 0 && (
              <p className='text-muted-foreground'>
                {t('And {{count}} more models', { count: hiddenCount })}
              </p>
            )}
          </div>
          <div className='flex shrink-0 flex-wrap gap-2'>
            {tab === 'unset-models' && visibleTabs.includes('models') && (
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => setActiveTab('models')}
              >
                {t('Show all models')}
              </Button>
            )}
            {tab === 'models' && visibleTabs.includes('unset-models') && (
              <Button
                type='button'
                size='sm'
                onClick={() => setActiveTab('unset-models')}
              >
                {t('Review prices')}
              </Button>
            )}
          </div>
        </AlertDescription>
      </Alert>
    )
  }

  const renderTabContent = (tab: RatioTabId) => {
    if (tab === 'models' || tab === 'unset-models') {
      return (
        <div className='flex min-h-0 flex-col gap-4'>
          {renderPriceAttention(tab)}
          <ModelRatioForm
            form={modelForm}
            savedValues={savedModelValues}
            onSave={saveModelRatios}
            onReset={handleResetRatios}
            isSaving={updateOption.isPending}
            isResetting={resetMutation.isPending}
            variant={tab === 'unset-models' ? 'unset' : 'default'}
          />
        </div>
      )
    }
    if (tab === 'groups') {
      return (
        <GroupRatioForm
          form={groupForm}
          onSave={saveGroupRatios}
          isSaving={updateOption.isPending}
        />
      )
    }
    if (tab === 'tool-prices') {
      return <ToolPriceSettings defaultValue={toolPricesDefault} />
    }
    return (
      <UpstreamRatioSync
        modelRatios={{
          ModelPrice: modelDefaults.ModelPrice,
          ModelRatio: modelDefaults.ModelRatio,
          CompletionRatio: modelDefaults.CompletionRatio,
          CacheRatio: modelDefaults.CacheRatio,
          CreateCacheRatio: modelDefaults.CreateCacheRatio,
          ImageRatio: modelDefaults.ImageRatio,
          AudioRatio: modelDefaults.AudioRatio,
          AudioCompletionRatio: modelDefaults.AudioCompletionRatio,
          'billing_setting.billing_mode': modelDefaults.BillingMode,
          'billing_setting.billing_expr': modelDefaults.BillingExpr,
        }}
      />
    )
  }

  const renderTabSwitcher = () => (
    <TabsList className={`grid w-fit max-w-full ${tabsGridClass}`}>
      {visibleTabs.map((tab) => (
        <TabsTrigger key={tab} value={tab}>
          {t(tabLabels[tab])}
        </TabsTrigger>
      ))}
    </TabsList>
  )

  return (
    <>
      {visibleTabs.length === 1 ? (
        <SettingsSection title={t(titleKey)}>
          {renderTabContent(defaultTab)}
        </SettingsSection>
      ) : (
        <Tabs
          value={activeTab}
          onValueChange={(value) => setActiveTab(value as RatioTabId)}
          className='h-full min-h-0 gap-6'
        >
          <SettingsPageTitleStatusPortal>
            {renderTabSwitcher()}
          </SettingsPageTitleStatusPortal>

          <SettingsSection title={t(titleKey)} className='min-h-0 flex-1'>
            {visibleTabs.map((tab) => (
              <TabsContent key={tab} value={tab} className='min-h-0'>
                {renderTabContent(tab)}
              </TabsContent>
            ))}
          </SettingsSection>
        </Tabs>
      )}

      <ConfirmDialog
        open={pendingPriceSave !== null}
        onOpenChange={(open) => {
          if (!open && !updateOption.isPending) setPendingPriceSave(null)
        }}
        title={t('Confirm price changes')}
        desc={t(
          'New prices apply to requests as soon as you save. {{count}} models change.',
          { count: pendingPriceSave?.rows.length ?? 0 }
        )}
        confirmText={t('Confirm and save')}
        isLoading={updateOption.isPending}
        handleConfirm={() => {
          void handleConfirmPriceSave()
        }}
        className='sm:max-w-lg'
      >
        <div className='flex min-h-0 flex-col gap-2'>
          <div className='text-sm font-medium'>
            {t('{{count}} unsaved price changes', {
              count: pendingPriceSave?.rows.length ?? 0,
            })}
          </div>
          <ul
            aria-label={t('Unsaved price changes')}
            className='flex max-h-72 min-h-0 flex-col gap-2 overflow-y-auto pe-1'
          >
            {(pendingPriceSave?.rows ?? []).map((row) => (
              <li key={row.name} className='rounded-lg border p-3'>
                <div className='flex items-center justify-between gap-2'>
                  <span
                    className='min-w-0 truncate text-sm font-medium'
                    title={row.name}
                  >
                    {row.name}
                  </span>
                  <Badge variant='outline'>
                    {row.isDraftDeleted ? t('Pending deletion') : t('Modified')}
                  </Badge>
                </div>
                <div className='text-muted-foreground mt-1 flex flex-col gap-0.5 text-xs'>
                  <span>
                    {t(getModeLabel((row.draft ?? row.saved)?.billingMode))}
                  </span>
                  <span>
                    {t('Saved price')}:{' '}
                    {row.saved
                      ? getPriceSummary(row.saved, t)
                      : t('Unset price')}
                  </span>
                  <span>
                    {t('Price after saving')}:{' '}
                    {row.draft
                      ? getPriceSummary(row.draft, t)
                      : t('Pending deletion')}
                  </span>
                </div>
              </li>
            ))}
          </ul>
        </div>
      </ConfirmDialog>

      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Reset all model prices?')}
        desc={t(
          'This will clear custom pricing ratios and revert to upstream defaults.'
        )}
        destructive
        isLoading={resetMutation.isPending}
        handleConfirm={handleConfirmReset}
        confirmText={t('Reset')}
      />
    </>
  )
}
