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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown } from 'lucide-react'
import { type FormEvent, useEffect, useState } from 'react'
import { useForm, useWatch, type Resolver } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import {
  SideDrawerSection,
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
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
import {
  getCurrencyDisplay,
  getCurrencyLabel,
} from '@/lib/currency'
import { getEditableQuotaStep } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'
import { addTimeToDate } from '@/lib/time'

import { createRedemption, getRedemption, updateRedemption } from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import {
  getRedemptionFormSchema,
  REDEMPTION_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformRedemptionToFormDefaults,
  type RedemptionFormValues,
} from '../lib'
import {
  canSubmitRedemptionUpdate,
  redemptionQuotaForSubmit,
  resolveRedemptionDetailResult,
  type RedemptionDetailStatus,
} from '../lib/redemption-detail'
import type { Redemption } from '../types'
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
  const isUpdate = Boolean(currentRow)
  const redemptionId = currentRow?.id
  const { triggerRefresh } = useRedemptions()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [operationalOpen, setOperationalOpen] = useState(false)

  const form = useForm<RedemptionFormValues>({
    resolver: zodResolver(
      getRedemptionFormSchema(t)
    ) as unknown as Resolver<RedemptionFormValues>,
    defaultValues: REDEMPTION_FORM_DEFAULT_VALUES,
  })

  const detailQuery = useQuery({
    queryKey: ['local-ext-redemption-detail', redemptionId],
    enabled: open && isUpdate && redemptionId !== undefined,
    retry: false,
    queryFn: async () => {
      if (redemptionId === undefined) {
        throw new Error(t(ERROR_MESSAGES.LOAD_FAILED))
      }
      const result = await getRedemption(redemptionId)
      const outcome = resolveRedemptionDetailResult({
        ignored: false,
        requestedId: redemptionId,
        activeId: redemptionId,
        result,
      })
      if (!outcome.ok || !result.data) {
        throw createServerError(result, t(ERROR_MESSAGES.LOAD_FAILED))
      }
      return result.data
    },
  })

  const loadedRedemption = detailQuery.data ?? null

  let loadState: RedemptionDetailStatus = 'ready'
  if (isUpdate) {
    if (detailQuery.data) {
      loadState = 'ready'
    } else if (detailQuery.isError) {
      loadState = 'error'
    } else {
      loadState = 'loading'
    }
  }
  const isLoadingRedemption = loadState === 'loading'
  const isUpdateReady = canSubmitRedemptionUpdate({
    isUpdate,
    status: loadState,
    loadedId: loadedRedemption?.id,
    rowId: currentRow?.id,
  })

  useEffect(() => {
    if (detailQuery.data) {
      form.reset(transformRedemptionToFormDefaults(detailQuery.data))
    }
  }, [detailQuery.data, form])

  const onSubmit = async (data: RedemptionFormValues) => {
    if (!isUpdateReady) return
    setIsSubmitting(true)
    try {
      const basePayload = transformFormDataToPayload(data)

      if (isUpdate && currentRow) {
        const quota = redemptionQuotaForSubmit({
          quotaDirty: form.getFieldState('quota_dollars').isDirty,
          baseQuota: basePayload.quota,
          loadedQuota: loadedRedemption?.quota,
          isUpdate,
          status: loadState,
          loadedId: loadedRedemption?.id,
          rowId: currentRow.id,
        })
        if (quota === null) return

        const result = await updateRedemption({
          ...basePayload,
          quota,
          id: currentRow.id,
        })
        if (!result.success) {
          handleServerError(result, t(ERROR_MESSAGES.UPDATE_FAILED))
          return
        }
        toast.success(t(SUCCESS_MESSAGES.REDEMPTION_UPDATED))
        onOpenChange(false)
        triggerRefresh()
        return
      }

      const result = await createRedemption(basePayload)
      if (!result.success) {
        handleServerError(result, t(ERROR_MESSAGES.CREATE_FAILED))
        return
      }
      const count = result.data?.length || 0
      toast.success(
        count > 1
          ? t('Successfully created {{count}} redemption codes', { count })
          : t(SUCCESS_MESSAGES.REDEMPTION_CREATED)
      )
      onOpenChange(false)
      triggerRefresh()
    } catch (error) {
      handleServerError(
        error,
        t(isUpdate ? ERROR_MESSAGES.UPDATE_FAILED : ERROR_MESSAGES.CREATE_FAILED)
      )
    } finally {
      setIsSubmitting(false)
    }
  }

  const handleFormSubmit = (event: FormEvent<HTMLFormElement>) => {
    void form.handleSubmit(onSubmit)(event)
  }

  const handleSetExpiry = (months: number, days: number, hours: number) => {
    form.setValue('expired_time', addTimeToDate(months, days, hours))
  }

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'
  const benefitType = useWatch({ control: form.control, name: 'benefit_type' })
  const isMakeupCard = benefitType === 'makeup_card'
  const includesConcurrency =
    benefitType === 'concurrency_stack' ||
    benefitType === 'concurrency_override' ||
    benefitType === 'mixed'

  let quotaLabel = t('Quota ({{currency}})', { currency: currencyLabel })
  if (isMakeupCard) {
    quotaLabel = t('Makeup card count')
  }

  let quotaPlaceholder = tokensOnly
    ? t('Enter quota in tokens')
    : t('Enter quota in {{currency}}', { currency: currencyLabel })
  if (isMakeupCard) {
    quotaPlaceholder = t('Enter makeup card count')
  }

  let quotaDescription = tokensOnly
    ? t('Enter the quota amount in tokens')
    : t('Enter the quota amount in {{currency}}', {
        currency: currencyLabel,
      })
  if (isMakeupCard) {
    quotaDescription = t('Number of makeup cards this redemption code grants')
  }

  let quotaStep = tokensOnly ? 1 : getEditableQuotaStep()
  if (isMakeupCard) {
    quotaStep = 1
  }

  let submitButtonLabel = t('Save changes')
  if (isLoadingRedemption) {
    submitButtonLabel = t('Loading...')
  } else if (isSubmitting) {
    submitButtonLabel = t('Saving...')
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className={sideDrawerContentClassName('sm:max-w-[600px]')}>
        <SheetHeader className={sideDrawerHeaderClassName()}>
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
            onSubmit={handleFormSubmit}
            className={sideDrawerFormClassName()}
            aria-busy={isLoadingRedemption}
          >
            <fieldset
              disabled={!isUpdateReady || isSubmitting}
              className='contents'
            >
              {loadState === 'error' && (
                <p className='text-destructive text-sm' role='alert'>
                  {t(ERROR_MESSAGES.LOAD_FAILED)}
                </p>
              )}
              <SideDrawerSection>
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
                          step={quotaStep}
                          placeholder={quotaPlaceholder}
                          onChange={(e) =>
                            field.onChange(
                              Number.parseFloat(e.target.value) || 0
                            )
                          }
                        />
                      </FormControl>
                      <FormDescription>{quotaDescription}</FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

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
                              field.onChange(
                                Number.parseInt(e.target.value, 10) || 1
                              )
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
              </SideDrawerSection>

              <SideDrawerSection>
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
                        </SelectContent>
                      </Select>
                      <FormDescription>
                        {t('Choose what benefit this redemption code provides')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                {includesConcurrency && (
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
                                {...field}
                                type='number'
                                min={1}
                                step={1}
                                onChange={(e) =>
                                  field.onChange(
                                    Number.parseInt(e.target.value, 10) || 0
                                  )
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
                                onClick={() =>
                                  field.onChange(addTimeToDate(1, 0, 0))
                                }
                              >
                                {t('1M')}
                              </Button>
                              <Button
                                type='button'
                                variant='outline'
                                size='sm'
                                onClick={() =>
                                  field.onChange(addTimeToDate(0, 7, 0))
                                }
                              >
                                {t('1W')}
                              </Button>
                              <Button
                                type='button'
                                variant='outline'
                                size='sm'
                                onClick={() =>
                                  field.onChange(addTimeToDate(0, 1, 0))
                                }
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
              </SideDrawerSection>

              <SideDrawerSection>
                <Collapsible
                  open={operationalOpen}
                  onOpenChange={setOperationalOpen}
                >
                  <CollapsibleTrigger
                    type='button'
                    className='flex w-full items-center justify-between rounded-md border px-3 py-2 text-sm font-medium'
                  >
                    <span>{t('Operational Info')}</span>
                    <ChevronDown
                      className={`h-4 w-4 transition-transform ${operationalOpen ? 'rotate-180' : ''}`}
                    />
                  </CollapsibleTrigger>
                  <CollapsibleContent className='mt-4 flex flex-col gap-4'>
                    {!isUpdate && (
                      <FormField
                        control={form.control}
                        name='key'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('Fixed Code')}</FormLabel>
                            <FormControl>
                              <Input
                                {...field}
                                value={field.value ?? ''}
                                placeholder={t('Leave empty to generate randomly')}
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'Optional fixed redemption code. Only applies when creating a single code.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    )}

                    <FormField
                      control={form.control}
                      name='batch_no'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Batch No')}</FormLabel>
                          <FormControl>
                            <Input {...field} value={field.value ?? ''} />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='campaign_name'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Campaign Name')}</FormLabel>
                          <FormControl>
                            <Input {...field} value={field.value ?? ''} />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='channel'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Channel')}</FormLabel>
                          <FormControl>
                            <Input {...field} value={field.value ?? ''} />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='source_platform'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Source Platform')}</FormLabel>
                          <FormControl>
                            <Input {...field} value={field.value ?? ''} />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='external_order_no'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('External Order No')}</FormLabel>
                          <FormControl>
                            <Input {...field} value={field.value ?? ''} />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='notes'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Notes')}</FormLabel>
                          <FormControl>
                            <Textarea
                              {...field}
                              value={field.value ?? ''}
                              className='min-h-20'
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </CollapsibleContent>
                </Collapsible>
              </SideDrawerSection>
            </fieldset>
          </form>
        </Form>
        <SheetFooter className={sideDrawerFooterClassName()}>
          <SheetClose render={<Button type='button' variant='outline' />}>
            {t('Close')}
          </SheetClose>
          <Button
            form='redemption-form'
            type='submit'
            disabled={isSubmitting || !isUpdateReady}
          >
            {submitButtonLabel}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
