import { useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { addTimeToDate } from '@/lib/time'
import { Badge } from '@/components/ui/badge'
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
import { getAdminPlans } from '../../subscriptions/api'
import type { PlanRecord } from '../../subscriptions/types'
import {
  createSubscriptionCode,
  updateSubscriptionCode,
  getSubscriptionCode,
} from '../api'
import { SUCCESS_MESSAGES } from '../constants'
import {
  getSubscriptionCodeFormSchema,
  type SubscriptionCodeFormValues,
  SUBSCRIPTION_CODE_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformSubscriptionCodeToFormDefaults,
} from '../lib'
import type { SubscriptionCode } from '../types'
import { useSubscriptionCodes } from './subscription-codes-provider'

type SubscriptionCodesMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: SubscriptionCode
}

export function SubscriptionCodesMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: SubscriptionCodesMutateDrawerProps) {
  const { t } = useTranslation()
  const isUpdate = !!currentRow
  const { triggerRefresh } = useSubscriptionCodes()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [plans, setPlans] = useState<PlanRecord[]>([])
  const [plansLoaded, setPlansLoaded] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)

  const form = useForm<SubscriptionCodeFormValues>({
    resolver: zodResolver(getSubscriptionCodeFormSchema(t)),
    defaultValues: SUBSCRIPTION_CODE_FORM_DEFAULT_VALUES,
  })

  useEffect(() => {
    if (open && !plansLoaded) {
      getAdminPlans()
        .then((result) => {
          if (result.success) {
            setPlans(result.data || [])
          }
        })
        .catch(() => setPlans([]))
        .finally(() => setPlansLoaded(true))
    }
  }, [open, plansLoaded])

  useEffect(() => {
    if (open && isUpdate && currentRow) {
      getSubscriptionCode(currentRow.id).then((result) => {
        if (result.success && result.data) {
          form.reset(transformSubscriptionCodeToFormDefaults(result.data))
        }
      })
    } else if (open && !isUpdate) {
      form.reset(SUBSCRIPTION_CODE_FORM_DEFAULT_VALUES)
    }
  }, [open, isUpdate, currentRow, form])

  const onSubmit = async (data: SubscriptionCodeFormValues) => {
    setIsSubmitting(true)
    try {
      const basePayload = transformFormDataToPayload(data)

      if (isUpdate && currentRow) {
        const result = await updateSubscriptionCode({
          ...basePayload,
          id: currentRow.id,
        })
        if (result.success) {
          toast.success(t(SUCCESS_MESSAGES.SUBSCRIPTION_CODE_UPDATED))
          onOpenChange(false)
          triggerRefresh()
        }
      } else {
        const result = await createSubscriptionCode(basePayload)
        if (result.success) {
          const count = result.data?.length || 0
          toast.success(
            count > 1
              ? t('Successfully created {{count}} subscription codes', {
                  count,
                })
              : t(SUCCESS_MESSAGES.SUBSCRIPTION_CODE_CREATED)
          )
          onOpenChange(false)
          triggerRefresh()
        }
      }
    } finally {
      setIsSubmitting(false)
    }
  }

  const handleSetExpiry = (months: number, days: number, hours: number) => {
    const newDate = addTimeToDate(months, days, hours)
    form.setValue('expires_at', newDate)
  }
  const selectedPlanId = form.watch('plan_id')
  const selectedPlan = plans.find((record) => record.plan.id === selectedPlanId)?.plan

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
              ? t('Update Subscription Code')
              : t('Create Subscription Code')}
          </SheetTitle>
          <SheetDescription>
            {isUpdate
              ? t('Update the subscription code by providing necessary info.')
              : t(
                  'Add new subscription code(s) by providing necessary info.'
                )}{' '}
            {t("Click save when you're done.")}
          </SheetDescription>
        </SheetHeader>

        <div className='flex-1 overflow-y-auto px-4 py-4 sm:px-6'>
          <Form {...form}>
            <form
              id='subscription-code-form'
              onSubmit={form.handleSubmit(onSubmit)}
              className='space-y-6'
            >
              <FormField
                control={form.control}
                name='name'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Name')}</FormLabel>
                    <FormControl>
                      <Input placeholder={t('Enter code name')} {...field} />
                    </FormControl>
                    <FormDescription>
                      {t('Optional. If empty, a name is generated from the selected plan.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='plan_id'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Subscription Plan')}</FormLabel>
                    <FormControl>
                      {plans.length > 0 ? (
                        <Select
                          onValueChange={(value) =>
                            field.onChange(Number(value))
                          }
                          value={field.value ? String(field.value) : ''}
                        >
                          <SelectTrigger>
                            <SelectValue
                              placeholder={t('Select subscription plan')}
                            />
                          </SelectTrigger>
                          <SelectContent>
                            {plans.map((record) => {
                              const plan = record.plan
                              return (
                                <SelectItem
                                  key={plan.id}
                                  value={String(plan.id)}
                                >
                                  #{plan.id} ·{' '}
                                  {plan.title || t('Untitled Plan')}
                                </SelectItem>
                              )
                            })}
                          </SelectContent>
                        </Select>
                      ) : (
                        <Input
                          type='number'
                          min={1}
                          placeholder={t('Enter subscription plan ID')}
                          value={field.value || ''}
                          onChange={(e) =>
                            field.onChange(Number(e.target.value))
                          }
                        />
                      )}
                    </FormControl>
                    <FormDescription>
                      {plans.length > 0
                        ? t(
                            'Choose the plan that will be granted after this subscription code is redeemed.'
                          )
                        : t(
                            'Enter the subscription plan ID. You can find it in Subscription Management.'
                          )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              {selectedPlan && (
                <div className='rounded-md border px-3 py-2 text-sm'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <div className='font-medium'>{t('Grants selected plan')}</div>
                    {selectedPlan.product_plan_key && (
                      <Badge variant='secondary'>
                        Miaowu {selectedPlan.product_plan_key}
                      </Badge>
                    )}
                    {selectedPlan.product_key && (
                      <Badge variant='outline'>{selectedPlan.product_key}</Badge>
                    )}
                  </div>
                  <p className='text-muted-foreground mt-1'>
                    {t('Product entitlement is inherited from the plan. Override it only for special campaigns.')}
                  </p>
                </div>
              )}

              {!isUpdate && (
                <FormField
                  control={form.control}
                  name='count'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Count')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={1}
                          max={1000}
                          placeholder={t('Enter count')}
                          {...field}
                          onChange={(e) =>
                            field.onChange(Number(e.target.value))
                          }
                        />
                      </FormControl>
                      <FormDescription>
                        {t('Number of codes to generate in this batch.')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}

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
              <div className='space-y-4'>
                <h3 className='text-sm font-medium'>
                  {t('Subscription Code Product Override')}
                </h3>
                <p className='text-muted-foreground text-sm'>
                  {t('Leave these empty for normal subscription codes. They are only for one-off entitlement overrides.')}
                </p>
                <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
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
                          {t('Leave empty to inherit from the selected plan.')}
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
                        <FormLabel>{t('Product Plan Key')}</FormLabel>
                        <Select
                          onValueChange={(value) =>
                            field.onChange(value === '__inherit__' ? '' : value)
                          }
                          value={field.value || ''}
                        >
                          <FormControl>
                            <SelectTrigger>
                              <SelectValue placeholder={t('Inherit from plan')} />
                            </SelectTrigger>
                          </FormControl>
                          <SelectContent>
                            <SelectItem value='__inherit__'>
                              {t('Inherit from plan')}
                            </SelectItem>
                            <SelectItem value='free'>free</SelectItem>
                            <SelectItem value='creator'>creator</SelectItem>
                            <SelectItem value='pro'>pro</SelectItem>
                            <SelectItem value='studio'>studio</SelectItem>
                          </SelectContent>
                        </Select>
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
                      <FormLabel>{t('Product Entitlements JSON')}</FormLabel>
                      <FormControl>
                        <Textarea
                          {...field}
                          className='min-h-24 font-mono text-xs'
                          placeholder='{"max_projects":20}'
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Optional override JSON for this subscription code only.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <FormField
                control={form.control}
                name='max_uses'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Max Uses')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        placeholder={t('Enter max uses')}
                        {...field}
                        onChange={(e) => field.onChange(Number(e.target.value))}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Maximum number of times this code can be used. 0 for unlimited.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='batch_no'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Batch No')}</FormLabel>
                    <FormControl>
                      <Input placeholder={t('Enter batch number')} {...field} />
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
                      <Input
                        placeholder={t('Enter campaign name')}
                        {...field}
                      />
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
                      <Input placeholder={t('Enter channel')} {...field} />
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
                      <Input
                        placeholder={t('Enter source platform')}
                        {...field}
                      />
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
                      <Input
                        placeholder={t('Enter external order number')}
                        {...field}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='expires_at'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Expiration Date')}</FormLabel>
                    <FormControl>
                      <DateTimePicker
                        value={field.value}
                        onChange={field.onChange}
                        placeholder={t('Pick an expiration date')}
                      />
                    </FormControl>
                    <FormDescription>
                      <span className='flex flex-wrap gap-1'>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          onClick={() => handleSetExpiry(1, 0, 0)}
                        >
                          {t('1 Month')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          onClick={() => handleSetExpiry(3, 0, 0)}
                        >
                          {t('3 Months')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          onClick={() => handleSetExpiry(6, 0, 0)}
                        >
                          {t('6 Months')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          onClick={() => handleSetExpiry(12, 0, 0)}
                        >
                          {t('1 Year')}
                        </Button>
                      </span>
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

                </CollapsibleContent>
              </Collapsible>
            </form>
          </Form>
        </div>

        <SheetFooter className='border-t px-4 py-3 sm:px-6'>
          <SheetClose render={<Button variant='outline' />}>
            {t('Cancel')}
          </SheetClose>
          <Button
            type='submit'
            form='subscription-code-form'
            disabled={isSubmitting}
          >
            {isSubmitting
              ? t('Saving...')
              : isUpdate
                ? t('Update')
                : t('Create')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
