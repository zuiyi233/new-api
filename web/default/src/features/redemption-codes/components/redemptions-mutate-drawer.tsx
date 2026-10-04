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
import { type FormEvent, useEffect, useRef, useState } from 'react'
import { useForm, type Resolver } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import {
  formatQuota,
  getEditableQuotaStep,
  parseQuotaFromDollars,
} from '@/lib/format'
import { addTimeToDate } from '@/lib/time'
import { Button } from '@/components/ui/button'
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
import { Textarea } from '@/components/ui/textarea'
import { DateTimePicker } from '@/components/datetime-picker'
import { sideDrawerFormClassName } from '@/components/drawer-layout'
import { createRedemption, updateRedemption, getRedemption } from '../api'
import { SUCCESS_MESSAGES } from '../constants'
import {
  getRedemptionFormSchema,
  type RedemptionFormValues,
  REDEMPTION_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformRedemptionToFormDefaults,
} from '../lib'
import {
  canSubmitRedemptionUpdate,
  redemptionQuotaForSubmit,
  resolveRedemptionDetailResult,
  type RedemptionDetailStatus,
} from '../lib/redemption-detail'
import { type Redemption } from '../types'
import { useRedemptions } from './redemptions-provider'

type RedemptionsMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: Redemption
}

export function RedemptionsMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: RedemptionsMutateDrawerProps) {
  const { t } = useTranslation()
  const isUpdate = !!currentRow
  // 稳定记录 ID：切换记录时只依赖 ID 变化重发详情请求，避免对象引用抖动。
  const redemptionId = currentRow?.id
  const { triggerRefresh } = useRedemptions()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [loadedRedemption, setLoadedRedemption] = useState<Redemption | null>(
    null
  )
  const [redemptionLoadState, setRedemptionLoadState] =
    useState<RedemptionDetailStatus>('idle')
  // 始终持有当前激活的记录 ID；详情请求到达时用它校验响应属主。
  const redemptionIdRef = useRef<number | undefined>(undefined)
  const schema = getRedemptionFormSchema(t)

  const form = useForm<RedemptionFormValues>({
    resolver: zodResolver(schema) as unknown as Resolver<RedemptionFormValues>,
    defaultValues: REDEMPTION_FORM_DEFAULT_VALUES,
  })

  // Load existing data when updating.
  // stale-response 保护：每次加载用 ignoreResult cleanup 作废旧的 in-flight
  // 请求；结果到达后还要通过 resolveRedemptionDetailResult 校验请求目标与
  // payload id，确保 A -> B 切换后 A 的迟到响应不会改写 B 的表单。
  useEffect(() => {
    if (!open) {
      setRedemptionLoadState('idle')
      setLoadedRedemption(null)
      return
    }

    if (!isUpdate || redemptionId === undefined) {
      // Create mode: defaults are immediately ready to submit.
      form.reset(REDEMPTION_FORM_DEFAULT_VALUES)
      setRedemptionLoadState('ready')
      setLoadedRedemption(null)
      return
    }

    let ignoreResult = false

    redemptionIdRef.current = redemptionId
    form.reset(REDEMPTION_FORM_DEFAULT_VALUES)
    setRedemptionLoadState('loading')
    setLoadedRedemption(null)

    void getRedemption(redemptionId)
      .then((result) => {
        const outcome = resolveRedemptionDetailResult({
          ignored: ignoreResult,
          requestedId: redemptionId,
          activeId: redemptionIdRef.current,
          result,
        })
        if (!outcome.apply) {
          return
        }
        if (!outcome.ok) {
          setRedemptionLoadState('error')
          toast.error(t('Failed to load'))
          return
        }
        form.reset(transformRedemptionToFormDefaults(result.data!))
        setLoadedRedemption(result.data!)
        setRedemptionLoadState('ready')
      })
      .catch((error: unknown) => {
        if (ignoreResult) return
        setRedemptionLoadState('error')
        toast.error(
          error instanceof Error ? error.message : t('Failed to load')
        )
      })

    return () => {
      ignoreResult = true
    }
  }, [open, isUpdate, redemptionId, form, t])

  const isLoadingRedemption = redemptionLoadState === 'loading'

  const onSubmit = async (data: RedemptionFormValues) => {
    // 未完成详情加载（loading/error/idle 或 ID 不匹配）时禁止更新提交；
    // create 模式不受影响。
    if (
      isUpdate &&
      (!currentRow ||
        !loadedRedemption ||
        !canSubmitRedemptionUpdate({
          isUpdate,
          status: redemptionLoadState,
          loadedId: loadedRedemption.id,
          rowId: currentRow.id,
        }))
    ) {
      return
    }
    setIsSubmitting(true)
    try {
      const basePayload = transformFormDataToPayload(data)

      if (isUpdate && currentRow) {
        // Guard update data integrity: keep the server-side quota exactly
        // when the user did not edit the editable amount; re-converting the
        // rounded display value could shift the stored quota by rounding.
        // Only the loaded redemption matching the current row may provide
        // the server quota (stale A data never reaches B).
        const quota = redemptionQuotaForSubmit({
          quotaDirty: form.getFieldState('quota_dollars').isDirty,
          baseQuota: basePayload.quota,
          loadedQuota: loadedRedemption?.quota,
          isUpdate,
          status: redemptionLoadState,
          loadedId: loadedRedemption?.id,
          rowId: currentRow.id,
        })
        if (quota === null) {
          return
        }
        const result = await updateRedemption({
          ...basePayload,
          quota,
          id: currentRow.id,
        })
        if (result.success) {
          toast.success(t(SUCCESS_MESSAGES.REDEMPTION_UPDATED))
          onOpenChange(false)
          triggerRefresh()
        } else {
          toast.error(result.message || t('Failed to update redemption code'))
        }
      } else {
        // Create mode
        const result = await createRedemption(basePayload)
        if (result.success) {
          const count = result.data?.length || 0
          toast.success(
            count > 1
              ? t('Successfully created {{count}} redemption codes', {
                  count,
                })
              : t(SUCCESS_MESSAGES.REDEMPTION_CREATED)
          )
          onOpenChange(false)
          triggerRefresh()
        } else {
          toast.error(result.message || t('Failed to create redemption code'))
        }
      }
    } catch (error: unknown) {
      toast.error(
        error instanceof Error
          ? error.message
          : t('Failed to save redemption code')
      )
    } finally {
      setIsSubmitting(false)
    }
  }

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    if (!isUpdate) {
      const name = form.getValues('name')
      if (!name?.trim()) {
        const quota = parseQuotaFromDollars(form.getValues('quota_dollars'))
        form.setValue('name', formatQuota(quota), { shouldValidate: true })
      }
    }

    void form.handleSubmit(onSubmit)(event)
  }

  const handleSetExpiry = (months: number, days: number, hours: number) => {
    const newDate = addTimeToDate(months, days, hours)
    form.setValue('expired_time', newDate)
  }

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'
  const benefitType = form.watch('benefit_type')
  const isMakeupCard = benefitType === 'makeup_card'
  const isProductEntitlement = benefitType === 'product_entitlement'
  const quotaLabel = isMakeupCard
    ? t('Makeup card count')
    : t('Quota ({{currency}})', { currency: currencyLabel })
  const quotaPlaceholder = isMakeupCard
    ? t('Enter makeup card count')
    : tokensOnly
      ? t('Enter quota in tokens')
      : t('Enter quota in {{currency}}', { currency: currencyLabel })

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
      <SheetContent className='flex h-dvh w-full flex-col gap-0 overflow-hidden p-0 sm:max-w-[600px]'>
        <SheetHeader className='border-b px-4 py-3 text-start sm:px-6 sm:py-4'>
          <SheetTitle>
            {isUpdate
              ? t('Update Redemption Code')
              : t('Create Redemption Code')}
          </SheetTitle>
          <SheetDescription>
            {isUpdate
              ? t('Update the redemption code by providing necessary info.')
              : t(
                  'Add new redemption code(s) by providing necessary info.'
                )}{' '}
            {t('Click save when you&apos;re done.')}
          </SheetDescription>
        </SheetHeader>
        <Form {...form}>
          <form
            id='redemption-form'
            onSubmit={handleSubmit}
            className={sideDrawerFormClassName()}
          >
            <FormField
              control={form.control}
              name='name'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Name')}</FormLabel>
                  <FormControl>
                    <Input {...field} placeholder={t('Enter a name')} />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Optional. If empty, a name is generated from the selected benefit.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            {!isProductEntitlement && (
              <FormField
                control={form.control}
                name='quota_dollars'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{quotaLabel}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        min={isMakeupCard ? 1 : 0}
                        step={
                          isMakeupCard || tokensOnly
                            ? 1
                            : getEditableQuotaStep()
                        }
                        placeholder={quotaPlaceholder}
                        onChange={(e) =>
                          field.onChange(parseFloat(e.target.value) || 0)
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {isMakeupCard
                        ? t(
                            'Number of makeup cards this redemption code grants'
                          )
                        : tokensOnly
                          ? t('Enter the quota amount in tokens')
                          : t('Enter the quota amount in {{currency}}', {
                              currency: currencyLabel,
                            })}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            <FormField
              control={form.control}
              name='expired_time'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Expiration Time')}</FormLabel>
                  <div className='space-y-2'>
                    <FormControl>
                      <DateTimePicker
                        value={field.value}
                        onChange={field.onChange}
                        placeholder={t('Never expires')}
                      />
                    </FormControl>
                    <div className='grid grid-cols-4 gap-1.5 sm:flex sm:gap-2'>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        onClick={() => handleSetExpiry(0, 0, 0)}
                      >
                        {t('Never')}
                      </Button>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        onClick={() => handleSetExpiry(1, 0, 0)}
                      >
                        {t('1M')}
                      </Button>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        onClick={() => handleSetExpiry(0, 7, 0)}
                      >
                        {t('1W')}
                      </Button>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        onClick={() => handleSetExpiry(0, 1, 0)}
                      >
                        {t('1 Day')}
                      </Button>
                    </div>
                  </div>
                  <FormDescription>
                    {t('Leave empty for never expires')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            {!isUpdate && (
              <FormField
                control={form.control}
                name='count'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Quantity')}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        min='1'
                        max='100'
                        placeholder={t('Number of codes to create')}
                        onChange={(e) =>
                          field.onChange(parseInt(e.target.value, 10) || 1)
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t('Create multiple redemption codes at once (1-100)')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            <FormField
              control={form.control}
              name='benefit_type'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Benefit Type')}</FormLabel>
                  <Select onValueChange={field.onChange} value={field.value}>
                    <FormControl>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      <SelectItem value='quota'>{t('Quota Only')}</SelectItem>
                      <SelectItem value='concurrency_stack'>
                        {t('Concurrency Stack')}
                      </SelectItem>
                      <SelectItem value='concurrency_override'>
                        {t('Concurrency Override')}
                      </SelectItem>
                      <SelectItem value='mixed'>
                        {t('Quota + Concurrency')}
                      </SelectItem>
                      <SelectItem value='makeup_card'>
                        {t('Makeup Cards')}
                      </SelectItem>
                      <SelectItem value='product_entitlement'>
                        {t('Product Entitlement')}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                  <FormDescription>
                    {t('Choose what benefit this redemption code provides')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            {(benefitType === 'concurrency_stack' ||
              benefitType === 'concurrency_override' ||
              benefitType === 'mixed') && (
              <>
                <FormField
                  control={form.control}
                  name='concurrency_mode'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Concurrency Mode')}</FormLabel>
                      <Select
                        onValueChange={field.onChange}
                        value={field.value}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent>
                          <SelectItem value='stack'>{t('Stack')}</SelectItem>
                          <SelectItem value='override'>
                            {t('Override')}
                          </SelectItem>
                        </SelectContent>
                      </Select>
                      <FormDescription>
                        {t(
                          'Stack adds to the current limit; Override replaces it'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='concurrency_value'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Concurrency Value')}</FormLabel>
                      <FormControl>
                        <div className='flex items-center gap-2'>
                          <Input
                            type='number'
                            min={1}
                            step={1}
                            {...field}
                            onChange={(e) =>
                              field.onChange(parseInt(e.target.value) || 0)
                            }
                          />
                          <span className='text-muted-foreground text-sm'>
                            {t('slots')}
                          </span>
                        </div>
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Number of concurrent slots to grant (must be greater than 0)'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='benefit_expires_at'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Concurrency Benefit Expiry')}</FormLabel>
                      <div className='space-y-2'>
                        <FormControl>
                          <DateTimePicker
                            value={field.value}
                            onChange={field.onChange}
                            placeholder={t('Never expires')}
                          />
                        </FormControl>
                        <div className='grid grid-cols-4 gap-1.5 sm:flex sm:gap-2'>
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            onClick={() => field.onChange(undefined)}
                          >
                            {t('Never')}
                          </Button>
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            onClick={() => {
                              const d = new Date()
                              d.setMonth(d.getMonth() + 1)
                              field.onChange(d)
                            }}
                          >
                            {t('1M')}
                          </Button>
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            onClick={() => {
                              const d = new Date()
                              d.setDate(d.getDate() + 7)
                              field.onChange(d)
                            }}
                          >
                            {t('1W')}
                          </Button>
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            onClick={() => {
                              const d = new Date()
                              d.setDate(d.getDate() + 1)
                              field.onChange(d)
                            }}
                          >
                            {t('1 Day')}
                          </Button>
                        </div>
                      </div>
                      <FormDescription>
                        {t(
                          'When the concurrency benefit expires. Leave empty for never.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </>
            )}

            {isProductEntitlement && (
              <div className='space-y-4'>
                <FormField
                  control={form.control}
                  name='product_plan_key'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Miaowu OS Plan')}</FormLabel>
                      <Select
                        onValueChange={field.onChange}
                        value={field.value || 'creator'}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent>
                          <SelectItem value='free'>free</SelectItem>
                          <SelectItem value='creator'>creator</SelectItem>
                          <SelectItem value='pro'>pro</SelectItem>
                          <SelectItem value='studio'>studio</SelectItem>
                        </SelectContent>
                      </Select>
                      <FormDescription>
                        {t(
                          'Default product is Miaowu OS. Use advanced settings only for special overrides.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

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
                  <CollapsibleContent className='mt-4 space-y-4'>
                    <FormField
                      control={form.control}
                      name='product_key'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Product Key')}</FormLabel>
                          <FormControl>
                            <Input {...field} placeholder='novel_product' />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Leave as novel_product for normal Miaowu OS redemption codes.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='product_entitlements_json'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>
                            {t('Product Entitlements JSON')}
                          </FormLabel>
                          <FormControl>
                            <Textarea
                              {...field}
                              className='min-h-24 font-mono text-xs'
                              placeholder='{"backend_storage_quota_bytes":2147483648,"max_projects":20}'
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Optional override JSON. Empty uses the default entitlements for the selected product plan.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </CollapsibleContent>
                </Collapsible>
              </div>
            )}
          </form>
        </Form>
        <SheetFooter className='grid grid-cols-2 gap-2 border-t px-4 py-3 sm:flex sm:px-6 sm:py-4'>
          <SheetClose render={<Button variant='outline' />}>
            {t('Close')}
          </SheetClose>
          <Button
            form='redemption-form'
            type='submit'
            disabled={isSubmitting || isLoadingRedemption}
          >
            {isSubmitting ? t('Saving...') : t('Save changes')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
