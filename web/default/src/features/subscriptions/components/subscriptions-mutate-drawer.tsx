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
import { useEffect, useState } from 'react'
import { useForm, type Resolver } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import {
  Bot,
  CalendarClock,
  ChevronDown,
  CreditCard,
  Database,
  FolderKanban,
  History,
  Settings2,
  Sparkles,
  Users,
  Zap,
  RefreshCw,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { sideDrawerSwitchItemClassName } from '@/components/drawer-layout'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getPaymentErrorTranslation } from '@/features/wallet/lib/payment'
import {
  createPlan,
  updatePlan,
  getGroups,
  createWaffoPancakeSubscriptionProduct,
  listWaffoPancakeSubscriptionProductOptions,
} from '../api'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { getDurationUnitOptions, getResetPeriodOptions } from '../constants'
import {
  getPlanFormSchema,
  PLAN_FORM_DEFAULTS,
  planToFormValues,
  formValuesToPlanPayload,
  type PlanFormValues,
} from '../lib'
import type { PlanRecord } from '../types'
import { useSubscriptions } from './subscriptions-provider'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: PlanRecord
}

type MiaowuPlanPreset = {
  id: string
  key: 'free' | 'creator' | 'pro' | 'studio'
  title: string
  subtitle: string
  price: number
  giftQuotaAmount: number
  billingLabel: string
  durationUnit: 'year' | 'month'
  durationValue: number
  sortOrder: number
  maxPurchasePerUser: number
  recommended?: boolean
  comingSoon?: boolean
  benefits: {
    storage: string
    projects: string
    agentRuns: string
    concurrency: string
    chapterHistory: string
    priorityQueue: string
  }
  entitlements: {
    backendStorageBytes: number
    vectorMemoryBytes: number
    maxProjects: number
    monthlyAgentRuns: number
    maxConcurrentRuns: number
    chapterHistoryLimit: number
    priorityQueue: boolean
    features: string[]
  }
  featureSummary: string
}

const MIAOWU_PRODUCT_KEY = 'novel_product'

const MIAOWU_PLAN_PRESETS: MiaowuPlanPreset[] = [
  {
    id: 'free-monthly',
    key: 'free',
    title: '喵呜免费试用',
    subtitle: '体验小说创作工作台基础链路',
    price: 0,
    giftQuotaAmount: 0,
    billingLabel: '免费',
    durationUnit: 'month',
    durationValue: 1,
    sortOrder: 10,
    maxPurchasePerUser: 0,
    benefits: {
      storage: '100 MB',
      projects: '2 个项目',
      agentRuns: '30 次/月',
      concurrency: '1 个并发',
      chapterHistory: '10 个历史版本',
      priorityQueue: '标准队列',
    },
    entitlements: {
      backendStorageBytes: 104857600,
      vectorMemoryBytes: 10485760,
      maxProjects: 2,
      monthlyAgentRuns: 30,
      maxConcurrentRuns: 1,
      chapterHistoryLimit: 10,
      priorityQueue: false,
      features: [
        'basic_editor',
        'reader',
        'import',
        'basic_export',
        'basic_worldbook',
        'character_info',
      ],
    },
    featureSummary: '基础编辑、阅读、导入、基础世界书/人物信息、基础导出',
  },
  {
    id: 'creator-monthly',
    key: 'creator',
    title: '喵呜创作者版',
    subtitle: '适合稳定写作、管理多个故事和持续迭代草稿',
    price: 19,
    giftQuotaAmount: 25,
    billingLabel: '月付',
    durationUnit: 'month',
    durationValue: 1,
    sortOrder: 20,
    maxPurchasePerUser: 0,
    recommended: true,
    benefits: {
      storage: '2 GB',
      projects: '20 个项目',
      agentRuns: '300 次/月',
      concurrency: '2 个并发',
      chapterHistory: '100 个历史版本',
      priorityQueue: '标准队列',
    },
    entitlements: {
      backendStorageBytes: 2147483648,
      vectorMemoryBytes: 104857600,
      maxProjects: 20,
      monthlyAgentRuns: 300,
      maxConcurrentRuns: 2,
      chapterHistoryLimit: 100,
      priorityQueue: false,
      features: [
        'basic_editor',
        'reader',
        'import',
        'basic_export',
        'basic_worldbook',
        'character_info',
        'chapter_history',
        'import_export',
        'relationships',
        'chapter_planning',
        'basic_consistency_check',
      ],
    },
    featureSummary: '完整章节历史、导入导出、人物关系、章节规划、基础一致性检查',
  },
  {
    id: 'creator-yearly',
    key: 'creator',
    title: '喵呜创作者版年付',
    subtitle: '创作者版年付套餐，适合长期连载作者',
    price: 168,
    giftQuotaAmount: 300,
    billingLabel: '年付',
    durationUnit: 'year',
    durationValue: 1,
    sortOrder: 21,
    maxPurchasePerUser: 0,
    benefits: {
      storage: '2 GB',
      projects: '20 个项目',
      agentRuns: '300 次/月',
      concurrency: '2 个并发',
      chapterHistory: '100 个历史版本',
      priorityQueue: '标准队列',
    },
    entitlements: {
      backendStorageBytes: 2147483648,
      vectorMemoryBytes: 104857600,
      maxProjects: 20,
      monthlyAgentRuns: 300,
      maxConcurrentRuns: 2,
      chapterHistoryLimit: 100,
      priorityQueue: false,
      features: [
        'basic_editor',
        'reader',
        'import',
        'basic_export',
        'basic_worldbook',
        'character_info',
        'chapter_history',
        'import_export',
        'relationships',
        'chapter_planning',
        'basic_consistency_check',
      ],
    },
    featureSummary: '完整章节历史、导入导出、人物关系、章节规划、基础一致性检查',
  },
  {
    id: 'pro-monthly',
    key: 'pro',
    title: '喵呜高频作者版',
    subtitle: '适合多项目并行、长篇连载和高频生产',
    price: 59,
    giftQuotaAmount: 65,
    billingLabel: '月付',
    durationUnit: 'month',
    durationValue: 1,
    sortOrder: 30,
    maxPurchasePerUser: 0,
    benefits: {
      storage: '20 GB',
      projects: '合理使用上限',
      agentRuns: '3000 次/月',
      concurrency: '5 个并发',
      chapterHistory: '500 个历史版本',
      priorityQueue: '优先队列',
    },
    entitlements: {
      backendStorageBytes: 21474836480,
      vectorMemoryBytes: 1073741824,
      maxProjects: 1000,
      monthlyAgentRuns: 3000,
      maxConcurrentRuns: 5,
      chapterHistoryLimit: 500,
      priorityQueue: true,
      features: [
        'basic_editor',
        'reader',
        'import',
        'basic_export',
        'basic_worldbook',
        'character_info',
        'chapter_history',
        'import_export',
        'relationships',
        'chapter_planning',
        'basic_consistency_check',
        'advanced_memory',
        'batch_export',
        'batch_import_export',
        'advanced_planning',
        'consistency_check',
        'character_arc_tracking',
        'priority_queue',
        'long_context_planning',
      ],
    },
    featureSummary: '高级长文记忆、批量导入导出、高级规划、一致性检查、人物弧光追踪',
  },
  {
    id: 'pro-yearly',
    key: 'pro',
    title: '喵呜高频作者版年付',
    subtitle: 'Pro 年付套餐，适合商业连载和高频生产',
    price: 588,
    giftQuotaAmount: 780,
    billingLabel: '年付',
    durationUnit: 'year',
    durationValue: 1,
    sortOrder: 31,
    maxPurchasePerUser: 0,
    benefits: {
      storage: '20 GB',
      projects: '合理使用上限',
      agentRuns: '3000 次/月',
      concurrency: '5 个并发',
      chapterHistory: '500 个历史版本',
      priorityQueue: '优先队列',
    },
    entitlements: {
      backendStorageBytes: 21474836480,
      vectorMemoryBytes: 1073741824,
      maxProjects: 1000,
      monthlyAgentRuns: 3000,
      maxConcurrentRuns: 5,
      chapterHistoryLimit: 500,
      priorityQueue: true,
      features: [
        'basic_editor',
        'reader',
        'import',
        'basic_export',
        'basic_worldbook',
        'character_info',
        'chapter_history',
        'import_export',
        'relationships',
        'chapter_planning',
        'basic_consistency_check',
        'advanced_memory',
        'batch_export',
        'batch_import_export',
        'advanced_planning',
        'consistency_check',
        'character_arc_tracking',
        'priority_queue',
        'long_context_planning',
      ],
    },
    featureSummary: '高级长文记忆、批量导入导出、高级规划、一致性检查、人物弧光追踪',
  },
  {
    id: 'studio-monthly',
    key: 'studio',
    title: '喵呜团队版',
    subtitle: '面向工作室、编辑团队和内容团队',
    price: 199,
    giftQuotaAmount: 220,
    billingLabel: '席位/月',
    durationUnit: 'month',
    durationValue: 1,
    sortOrder: 40,
    maxPurchasePerUser: 0,
    comingSoon: true,
    benefits: {
      storage: '100 GB 起',
      projects: '团队项目池',
      agentRuns: '10000 次/月',
      concurrency: '10 个并发',
      chapterHistory: '1000 个历史版本',
      priorityQueue: '优先队列',
    },
    entitlements: {
      backendStorageBytes: 107374182400,
      vectorMemoryBytes: 5368709120,
      maxProjects: 10000,
      monthlyAgentRuns: 10000,
      maxConcurrentRuns: 10,
      chapterHistoryLimit: 1000,
      priorityQueue: true,
      features: [
        'basic_editor',
        'reader',
        'import',
        'basic_export',
        'basic_worldbook',
        'character_info',
        'chapter_history',
        'import_export',
        'relationships',
        'chapter_planning',
        'basic_consistency_check',
        'advanced_memory',
        'batch_export',
        'batch_import_export',
        'advanced_planning',
        'consistency_check',
        'character_arc_tracking',
        'priority_queue',
        'long_context_planning',
        'team_workspace',
        'shared_project_pool',
        'team_audit_log',
      ],
    },
    featureSummary: '团队席位、共享项目池、成员权限、审计日志、组织模板、共享知识库',
  },
]

const MIAOWU_PLAN_LABELS: Record<MiaowuPlanPreset['key'], string> = {
  free: '免费版',
  creator: '创作者版',
  pro: '高频作者版',
  studio: '团队版',
}

export function SubscriptionsMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: Props) {
  const { t } = useTranslation()
  const isEdit = !!currentRow?.plan?.id
  const { triggerRefresh } = useSubscriptions()
  const { meta: currencyMeta } = getCurrencyDisplay()
  const tokensOnly = currencyMeta.kind === 'tokens'
  const currencyLabel = getCurrencyLabel()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [groupOptions, setGroupOptions] = useState<string[]>([])
  const [creatingPancakeProduct, setCreatingPancakeProduct] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [pancakeProducts, setPancakeProducts] = useState<
    { id: string; name: string; status: string }[]
  >([])

  const schema = getPlanFormSchema(t)
  const form = useForm<PlanFormValues>({
    resolver: zodResolver(schema) as unknown as Resolver<PlanFormValues>,
    defaultValues: PLAN_FORM_DEFAULTS,
  })

  useEffect(() => {
    if (open) {
      if (currentRow?.plan) {
        form.reset(planToFormValues(currentRow.plan))
      } else {
        form.reset(PLAN_FORM_DEFAULTS)
      }
      getGroups()
        .then((res) => {
          if (res.success) setGroupOptions(res.data || [])
        })
        .catch(() => {})
      // Best-effort — empty list still lets the operator use "+ Create".
      listWaffoPancakeSubscriptionProductOptions()
        .then((res) => {
          if (
            res.message === 'success' &&
            typeof res.data === 'object' &&
            res.data &&
            Array.isArray((res.data as { products?: unknown }).products)
          ) {
            setPancakeProducts(
              (res.data as { products: typeof pancakeProducts }).products
            )
          } else {
            setPancakeProducts([])
          }
        })
        .catch(() => setPancakeProducts([]))
    }
  }, [open, currentRow, form])

  const durationUnit = form.watch('duration_unit')
  const resetPeriod = form.watch('quota_reset_period')
  // Gate "+ Create on Pancake" on the same checks the mint handler runs.
  const watchedTitle = form.watch('title')
  const watchedPrice = form.watch('price_amount')
  const pancakeCreateReady =
    typeof watchedTitle === 'string' &&
    watchedTitle.trim().length > 0 &&
    Number(watchedPrice ?? 0) > 0

  const onSubmit = async (values: PlanFormValues) => {
    setIsSubmitting(true)
    try {
      const payload = formValuesToPlanPayload(values)
      if (isEdit && currentRow?.plan?.id) {
        const res = await updatePlan(currentRow.plan.id, payload)
        if (res.success) {
          toast.success(t('Update succeeded'))
          onOpenChange(false)
          triggerRefresh()
        }
      } else {
        const res = await createPlan(payload)
        if (res.success) {
          toast.success(t('Create succeeded'))
          onOpenChange(false)
          triggerRefresh()
        }
      }
    } catch {
      toast.error(t('Request failed'))
    } finally {
      setIsSubmitting(false)
    }
  }

  // Mints a Pancake OnetimeProduct (not SubscriptionProduct — see
  // controller) using persisted creds + the form's title/price, then
  // pins the returned PROD_ ID into the form field.
  const handleCreatePancakeProduct = async () => {
    const title = form.getValues('title').trim()
    const priceAmount = Number(form.getValues('price_amount') || 0)
    if (!title) {
      toast.error(t('Plan title is required'))
      return
    }
    if (priceAmount <= 0) {
      toast.error(t('Plan price must be greater than zero'))
      return
    }
    setCreatingPancakeProduct(true)
    try {
      const res = await createWaffoPancakeSubscriptionProduct({
        name: title,
        amount: priceAmount.toFixed(2),
      })
      if (
        res.message === 'success' &&
        typeof res.data === 'object' &&
        res.data
      ) {
        const created = res.data as { product_id: string; product_name: string }
        form.setValue('waffo_pancake_product_id', created.product_id, {
          shouldDirty: true,
        })
        // Refetch from GraphQL so the dropdown reflects authoritative state.
        try {
          const refresh = await listWaffoPancakeSubscriptionProductOptions()
          if (
            refresh.message === 'success' &&
            typeof refresh.data === 'object' &&
            refresh.data &&
            Array.isArray((refresh.data as { products?: unknown }).products)
          ) {
            setPancakeProducts(
              (refresh.data as { products: typeof pancakeProducts }).products
            )
          }
        } catch {
          // Best-effort — form value already points at the new product;
          // raw-ID fallback covers the missing label.
        }
        toast.success(
          `${t('Waffo Pancake product created')}: ${created.product_id}`
        )
      } else {
        const reason =
          getPaymentErrorTranslation(res) ??
          (typeof res.data === 'string' ? res.data : undefined)
        toast.error(
          reason
            ? `${t('Waffo Pancake product creation failed')}: ${reason}`
            : t('Waffo Pancake product creation failed')
        )
      }
    } catch (err) {
      toast.error(
        `${t('Waffo Pancake product creation failed')}: ${err instanceof Error ? err.message : String(err)}`
      )
    } finally {
      setCreatingPancakeProduct(false)
    }
  }

  const durationUnitOpts = getDurationUnitOptions(t)
  const resetPeriodOpts = getResetPeriodOptions(t)
  const watchedProductPlanKey = form.watch('product_plan_key')
  const selectedMiaowuPreset =
    MIAOWU_PLAN_PRESETS.find(
      (item) =>
        item.key === watchedProductPlanKey &&
        item.durationUnit === form.watch('duration_unit') &&
        item.durationValue === Number(form.watch('duration_value') || 1)
    ) || MIAOWU_PLAN_PRESETS.find((item) => item.key === watchedProductPlanKey)

  const applyMiaowuPreset = (presetId: string) => {
    const preset = MIAOWU_PLAN_PRESETS.find((item) => item.id === presetId)
    if (!preset) return
    form.setValue('title', preset.title, { shouldDirty: true })
    form.setValue('subtitle', preset.subtitle, { shouldDirty: true })
    form.setValue('price_amount', preset.price, { shouldDirty: true })
    form.setValue('gift_quota_amount', preset.giftQuotaAmount, {
      shouldDirty: true,
    })
    form.setValue('duration_unit', preset.durationUnit, { shouldDirty: true })
    form.setValue('duration_value', preset.durationValue, { shouldDirty: true })
    form.setValue('custom_seconds', 0, { shouldDirty: true })
    form.setValue('total_amount', 0, { shouldDirty: true })
    form.setValue('max_purchase_per_user', preset.maxPurchasePerUser, {
      shouldDirty: true,
    })
    form.setValue('sort_order', preset.sortOrder, { shouldDirty: true })
    form.setValue('quota_reset_period', 'never', { shouldDirty: true })
    form.setValue('quota_reset_custom_seconds', 0, { shouldDirty: true })
    form.setValue('product_key', MIAOWU_PRODUCT_KEY, { shouldDirty: true })
    form.setValue('product_plan_key', preset.key, { shouldDirty: true })
    form.setValue(
      'backend_storage_quota_bytes',
      preset.entitlements.backendStorageBytes,
      { shouldDirty: true }
    )
    form.setValue(
      'vector_memory_quota_bytes',
      preset.entitlements.vectorMemoryBytes,
      { shouldDirty: true }
    )
    form.setValue('max_projects', preset.entitlements.maxProjects, {
      shouldDirty: true,
    })
    form.setValue(
      'monthly_agent_runs',
      preset.entitlements.monthlyAgentRuns,
      { shouldDirty: true }
    )
    form.setValue(
      'max_concurrent_runs',
      preset.entitlements.maxConcurrentRuns,
      { shouldDirty: true }
    )
    form.setValue(
      'chapter_history_limit',
      preset.entitlements.chapterHistoryLimit,
      { shouldDirty: true }
    )
    form.setValue('priority_queue', preset.entitlements.priorityQueue, {
      shouldDirty: true,
    })
    form.setValue('features_text', preset.entitlements.features.join('\n'), {
      shouldDirty: true,
    })
    form.setValue('product_entitlements_json', '', { shouldDirty: true })
    form.setValue('enabled', !preset.comingSoon, { shouldDirty: true })
  }

  return (
    <Sheet
      open={open}
      onOpenChange={(v) => {
        onOpenChange(v)
        if (!v) {
          form.reset()
        }
      }}
    >
      <SheetContent className='flex h-dvh w-full flex-col gap-0 overflow-hidden p-0 sm:max-w-[760px]'>
        <SheetHeader className='border-b px-4 py-3 text-start sm:px-6 sm:py-4'>
          <SheetTitle>
            {isEdit ? t('Update plan info') : t('Create new subscription plan')}
          </SheetTitle>
          <SheetDescription>
            {isEdit
              ? t('Modify existing subscription plan configuration')
              : t(
                  'Fill in the following info to create a new subscription plan'
                )}
          </SheetDescription>
        </SheetHeader>
        <Form {...form}>
          <form
            id='subscription-form'
            onSubmit={form.handleSubmit(onSubmit)}
            className='flex-1 space-y-4 overflow-y-auto px-3 py-3 pb-4 sm:space-y-6 sm:px-4'
          >
            {/* Basic Info */}
            <div className='space-y-4'>
              <h3 className='flex items-center gap-2 text-sm font-medium'>
                <Settings2 className='h-4 w-4' />
                {t('Basic Info')}
              </h3>

              <div className='space-y-3 rounded-md border p-3'>
                  <div className='flex flex-wrap items-start justify-between gap-2'>
                    <div className='space-y-1'>
                      <div className='flex flex-wrap items-center gap-2'>
                        <Sparkles className='h-4 w-4' />
                        <span className='text-sm font-medium'>
                          {t('喵呜小说套餐')}
                        </span>
                        <Badge variant='secondary'>{t('小说产品')}</Badge>
                      </div>
                      <p className='text-muted-foreground text-xs'>
                        {t(
                          isEdit
                            ? 'Applying a preset replaces the plan configuration but does not save it. You can refine the values before submitting.'
                            : '选择预设后会自动填写价格、赠送额度、有效期、产品标识、套餐标识和默认权益。'
                        )}
                      </p>
                    </div>
                  </div>
                  <div className='grid grid-cols-1 gap-2 sm:grid-cols-2'>
                    {MIAOWU_PLAN_PRESETS.map((preset) => (
                      <Button
                        key={preset.id}
                        type='button'
                        variant='outline'
                        onClick={() => applyMiaowuPreset(preset.id)}
                        className='h-auto justify-start p-3 text-left'
                      >
                        <span className='flex w-full flex-col gap-2'>
                          <span className='flex flex-wrap items-center gap-2'>
                            <span className='font-medium'>{preset.title}</span>
                            {preset.recommended && (
                              <Badge variant='default'>{t('Recommended')}</Badge>
                            )}
                            {preset.comingSoon && (
                              <Badge variant='outline'>{t('v2')}</Badge>
                            )}
                          </span>
                          <span className='text-muted-foreground text-xs'>
                            ¥{preset.price} · {preset.billingLabel} · {t('赠送')} ¥{preset.giftQuotaAmount} · {preset.benefits.storage}
                          </span>
                        </span>
                      </Button>
                    ))}
                  </div>
                </div>

              {selectedMiaowuPreset && (
                <div className='space-y-3 rounded-md border p-3 text-sm'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <span className='font-medium'>
                      {t('喵呜权益预览')}
                    </span>
                    <Badge variant='secondary'>
                      {MIAOWU_PLAN_LABELS[selectedMiaowuPreset.key]}
                    </Badge>
                    <Badge variant='outline'>
                      {selectedMiaowuPreset.billingLabel}
                    </Badge>
                  </div>
                  <div className='grid grid-cols-2 gap-2 text-xs sm:grid-cols-3'>
                    <div className='flex items-center gap-2'>
                      <Database className='h-3.5 w-3.5' />
                      <span>{selectedMiaowuPreset.benefits.storage}</span>
                    </div>
                    <div className='flex items-center gap-2'>
                      <FolderKanban className='h-3.5 w-3.5' />
                      <span>{selectedMiaowuPreset.benefits.projects}</span>
                    </div>
                    <div className='flex items-center gap-2'>
                      <Bot className='h-3.5 w-3.5' />
                      <span>{selectedMiaowuPreset.benefits.agentRuns}</span>
                    </div>
                    <div className='flex items-center gap-2'>
                      <Zap className='h-3.5 w-3.5' />
                      <span>{selectedMiaowuPreset.benefits.concurrency}</span>
                    </div>
                    <div className='flex items-center gap-2'>
                      <History className='h-3.5 w-3.5' />
                      <span>{selectedMiaowuPreset.benefits.chapterHistory}</span>
                    </div>
                    <div className='flex items-center gap-2'>
                      <Users className='h-3.5 w-3.5' />
                      <span>{selectedMiaowuPreset.benefits.priorityQueue}</span>
                    </div>
                  </div>
                  <p className='text-muted-foreground text-xs'>
                    {selectedMiaowuPreset.featureSummary}
                  </p>
                  <p className='text-muted-foreground text-xs'>
                    {t('浏览器缓存不会作为会员权益展示，它仍然属于本地数据保护设置。')}
                  </p>
                </div>
              )}

              <FormField
                control={form.control}
                name='title'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Plan Title')}</FormLabel>
                    <FormControl>
                      <Input {...field} placeholder={t('e.g. Basic Plan')} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='subtitle'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Plan Subtitle')}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        placeholder={t('e.g. Suitable for light usage')}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <FormField
                  control={form.control}
                  name='price_amount'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('套餐金额')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          step='0.01'
                          min={0}
                          onChange={(e) =>
                            field.onChange(parseFloat(e.target.value) || 0)
                          }
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Amount the user pays to purchase this plan; the actual currency depends on the payment gateway.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='total_amount'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('总额度')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          min={0}
                          step={tokensOnly ? 1 : 0.01}
                          placeholder={
                            tokensOnly
                              ? t('Enter quota in tokens')
                              : t('Enter quota in {{currency}}', {
                                  currency: currencyLabel,
                                })
                          }
                          onChange={(e) =>
                            field.onChange(parseFloat(e.target.value) || 0)
                          }
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          '仅当这个套餐需要直接作为 NewAPI 订阅额度池时填写。绑定小说产品时，填 0 表示不启用订阅额度池，只发放产品权益和赠送额度。'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <FormField
                control={form.control}
                name='gift_quota_amount'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('赠送额度金额')}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        step='0.01'
                        min={0}
                        onChange={(e) =>
                          field.onChange(parseFloat(e.target.value) || 0)
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t('按充值规则自动换算为用户钱包额度。例如填写 25 表示赠送 25 元等值额度。')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <FormField
                  control={form.control}
                  name='upgrade_group'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('升级分组')}</FormLabel>
                      <Select
                        items={[
                          { value: '__none__', label: t('不升级分组') },
                          ...groupOptions.map((g) => ({ value: g, label: g })),
                        ]}
                        onValueChange={(v) =>
                            field.onChange(v === '__none__' ? '' : v)
                        }
                        value={field.value || ''}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue placeholder={t('不升级分组')} />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            <SelectItem value='__none__'>
                              {t('不升级分组')}
                            </SelectItem>
                            {groupOptions.map((g) => (
                              <SelectItem key={g} value={g}>
                                {g}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='downgrade_group'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Downgrade Group')}</FormLabel>
                      <Select
                        items={[
                          {
                            value: '__none__',
                            label: t('Downgrade to pre-purchase group'),
                          },
                          ...groupOptions.map((g) => ({ value: g, label: g })),
                        ]}
                        onValueChange={(v) =>
                          field.onChange(v === '__none__' ? '' : v)
                        }
                        value={field.value || ''}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue
                              placeholder={t('Downgrade to pre-purchase group')}
                            />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            <SelectItem value='__none__'>
                              {t('Downgrade to pre-purchase group')}
                            </SelectItem>
                            {groupOptions.map((g) => (
                              <SelectItem key={g} value={g}>
                                {g}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormDescription>
                        {t('Downgrade to this group after the subscription expires')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='max_purchase_per_user'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('购买限制')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          min={0}
                          onChange={(e) =>
                            field.onChange(parseInt(e.target.value, 10) || 0)
                          }
                        />
                      </FormControl>
                      <FormDescription>
                        {t('0 means unlimited')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <FormField
                  control={form.control}
                  name='sort_order'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('排序')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          onChange={(e) =>
                            field.onChange(parseInt(e.target.value, 10) || 0)
                          }
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <div className='flex flex-col gap-3'>
                <FormField
                  control={form.control}
                  name='allow_balance_pay'
                  render={({ field }) => (
                    <FormItem className='flex flex-row items-center gap-2 pt-8'>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                      <FormLabel className='!mt-0'>
                        {t('Allow balance redemption')}
                      </FormLabel>
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='enabled'
                  render={({ field }) => (
                    <FormItem className='flex flex-row items-center gap-2 pt-8'>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                      <FormLabel className='!mt-0'>
                        {t('Enabled Status')}
                      </FormLabel>
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='allow_wallet_overflow'
                  render={({ field }) => (
                    <FormItem className={sideDrawerSwitchItemClassName()}>
                      <FormLabel className='!mt-0'>
                        {t('Allow wallet balance after quota used up')}
                      </FormLabel>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />
              </div>
            </div>

            {/* Duration Settings */}
            <div className='space-y-4'>
              <h3 className='flex items-center gap-2 text-sm font-medium'>
                <CalendarClock className='h-4 w-4' />
                {t('有效期设置')}
              </h3>

              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <FormField
                  control={form.control}
                  name='duration_unit'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Duration Unit')}</FormLabel>
                      <Select
                        items={[
                          ...durationUnitOpts.map((o) => ({
                            value: o.value,
                            label: o.label,
                          })),
                        ]}
                        onValueChange={field.onChange}
                        value={field.value}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            {durationUnitOpts.map((o) => (
                              <SelectItem key={o.value} value={o.value}>
                                {o.label}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                {durationUnit === 'custom' ? (
                  <FormField
                    control={form.control}
                    name='custom_seconds'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Custom Seconds')}</FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={1}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                ) : (
                  <FormField
                    control={form.control}
                    name='duration_value'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Duration Value')}</FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={1}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}
              </div>
            </div>

            <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
              <CollapsibleTrigger
                type='button'
                className='flex w-full items-center justify-between rounded-md border px-3 py-2 text-sm font-medium'
              >
                <span>{t('Advanced settings')}</span>
                <ChevronDown
                  className={`h-4 w-4 transition-transform ${advancedOpen ? 'rotate-180' : ''}`}
                />
              </CollapsibleTrigger>
              <CollapsibleContent className='mt-4 space-y-6'>
            {/* Quota Reset */}
            <div className='space-y-4'>
              <h3 className='flex items-center gap-2 text-sm font-medium'>
                <RefreshCw className='h-4 w-4' />
                {t('Quota Reset')}
              </h3>

              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <FormField
                  control={form.control}
                  name='quota_reset_period'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Reset Cycle')}</FormLabel>
                      <Select
                        items={[
                          ...resetPeriodOpts.map((o) => ({
                            value: o.value,
                            label: o.label,
                          })),
                        ]}
                        onValueChange={field.onChange}
                        value={field.value}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            {resetPeriodOpts.map((o) => (
                              <SelectItem key={o.value} value={o.value}>
                                {o.label}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='quota_reset_custom_seconds'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Custom Seconds')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          min={0}
                          disabled={resetPeriod !== 'custom'}
                          onChange={(e) =>
                            field.onChange(parseInt(e.target.value, 10) || 0)
                          }
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>
            </div>

            {/* Product Entitlement */}
            <div className='space-y-4'>
              <h3 className='flex items-center gap-2 text-sm font-medium'>
                <Settings2 className='h-4 w-4' />
                {t('产品权益')}
              </h3>

              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <FormField
                  control={form.control}
                  name='product_key'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('产品标识')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          placeholder='novel_product'
                        />
                      </FormControl>
                      <FormDescription>
                        {t('留空则这个订阅只影响 NewAPI 额度。')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='product_plan_key'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('产品套餐标识')}</FormLabel>
                      <Select
                        items={[
                          { value: '__none__', label: t('不绑定产品套餐') },
                          { value: 'free', label: MIAOWU_PLAN_LABELS.free },
                          {
                            value: 'creator',
                            label: MIAOWU_PLAN_LABELS.creator,
                          },
                          { value: 'pro', label: MIAOWU_PLAN_LABELS.pro },
                          { value: 'studio', label: MIAOWU_PLAN_LABELS.studio },
                        ]}
                        onValueChange={(v) =>
                          field.onChange(v === '__none__' ? '' : v)
                        }
                        value={field.value || ''}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue placeholder={t('不绑定产品套餐')} />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            <SelectItem value='__none__'>
                              {t('不绑定产品套餐')}
                            </SelectItem>
                            <SelectItem value='free'>
                              {MIAOWU_PLAN_LABELS.free}
                            </SelectItem>
                            <SelectItem value='creator'>
                              {MIAOWU_PLAN_LABELS.creator}
                            </SelectItem>
                            <SelectItem value='pro'>
                              {MIAOWU_PLAN_LABELS.pro}
                            </SelectItem>
                            <SelectItem value='studio'>
                              {MIAOWU_PLAN_LABELS.studio}
                            </SelectItem>
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <div className='space-y-3'>
                <div className='flex items-center gap-2 text-sm font-medium'>
                  <Bot className='h-4 w-4' />
                  {t('Product entitlement limits')}
                </div>
                <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                  <FormField
                    control={form.control}
                    name='backend_storage_quota_bytes'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='flex items-center gap-1.5'>
                          <Database className='h-3.5 w-3.5' />
                          {t('Backend storage bytes')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={0}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='vector_memory_quota_bytes'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='flex items-center gap-1.5'>
                          <Database className='h-3.5 w-3.5' />
                          {t('Vector memory bytes')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={0}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='max_projects'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='flex items-center gap-1.5'>
                          <FolderKanban className='h-3.5 w-3.5' />
                          {t('Max projects')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={0}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='monthly_agent_runs'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='flex items-center gap-1.5'>
                          <Bot className='h-3.5 w-3.5' />
                          {t('Monthly agent runs')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={0}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='max_concurrent_runs'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='flex items-center gap-1.5'>
                          <Zap className='h-3.5 w-3.5' />
                          {t('Concurrent runs')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={0}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='chapter_history_limit'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='flex items-center gap-1.5'>
                          <History className='h-3.5 w-3.5' />
                          {t('Chapter history')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min={0}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value, 10) || 0)
                            }
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='priority_queue'
                    render={({ field }) => (
                      <FormItem className='flex flex-row items-center gap-2 pt-8'>
                        <FormControl>
                          <Switch
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                        <FormLabel className='!mt-0'>
                          {t('Priority queue')}
                        </FormLabel>
                      </FormItem>
                    )}
                  />
                </div>

                <FormField
                  control={form.control}
                  name='features_text'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Feature flags')}</FormLabel>
                      <FormControl>
                        <Textarea
                          {...field}
                          className='min-h-24 font-mono text-xs'
                          placeholder={'basic_editor\nchapter_history\npriority_queue'}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('One feature key per line.')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <FormField
                control={form.control}
                name='product_entitlements_json'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('产品权益 JSON')}</FormLabel>
                    <FormControl>
                      <Textarea
                        {...field}
                        className='min-h-28 font-mono text-xs'
                        placeholder='{"backend_storage_quota_bytes":2147483648,"max_projects":20}'
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Optional raw JSON merged with the fields above. Field inputs take precedence.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </div>

            {/* Payment Config */}
            <div className='space-y-4'>
              <h3 className='flex items-center gap-2 text-sm font-medium'>
                <CreditCard className='h-4 w-4' />
                {t('Third-party Payment Config')}
              </h3>

              <FormField
                control={form.control}
                name='stripe_price_id'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Stripe 价格标识')}</FormLabel>
                    <FormControl>
                      <Input {...field} placeholder='price_...' />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='creem_product_id'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Creem 商品标识')}</FormLabel>
                    <FormControl>
                      <Input {...field} placeholder='prod_...' />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='waffo_pancake_product_id'
                render={({ field }) => {
                  // Raw-ID fallback for IDs not yet in the catalog.
                  const items = pancakeProducts.map((p) => ({
                    value: p.id,
                    label: `${p.name} (${p.id})`,
                  }))
                  if (
                    field.value &&
                    !pancakeProducts.some((p) => p.id === field.value)
                  ) {
                    items.push({ value: field.value, label: field.value })
                  }
                  return (
                    <FormItem>
                      <FormLabel>{t('Waffo Pancake 商品标识')}</FormLabel>
                      <div className='flex gap-2'>
                        <Select
                          items={items}
                          value={field.value || ''}
                          onValueChange={(v) => field.onChange(v)}
                          disabled={items.length === 0}
                        >
                          <SelectTrigger className='w-full flex-1'>
                            <SelectValue placeholder={t('Select a product')} />
                          </SelectTrigger>
                          <SelectContent>
                            {items.map((item) => (
                              <SelectItem key={item.value} value={item.value}>
                                {item.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                        <Button
                          type='button'
                          variant='outline'
                          onClick={handleCreatePancakeProduct}
                          disabled={
                            creatingPancakeProduct || !pancakeCreateReady
                          }
                          className='shrink-0'
                        >
                          {creatingPancakeProduct
                            ? t('Creating...')
                            : `+ ${t('Create')}`}
                        </Button>
                      </div>
                      <FormDescription>
                        {t(
                          'Creates a Pancake product in the saved store using this plan’s title and price. Requires Waffo Pancake to be fully configured in Payment settings first.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )
                }}
              />
            </div>
              </CollapsibleContent>
            </Collapsible>
          </form>
        </Form>
        <SheetFooter className='grid grid-cols-2 gap-2 border-t px-4 py-3 sm:flex sm:px-6 sm:py-4'>
          <SheetClose render={<Button variant='outline' />}>
            {t('Close')}
          </SheetClose>
          <Button
            form='subscription-form'
            type='submit'
            disabled={isSubmitting}
          >
            {isSubmitting ? t('Saving...') : t('Save changes')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
