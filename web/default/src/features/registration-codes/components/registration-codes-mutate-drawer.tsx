import { useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { createRegistrationCode, updateRegistrationCode, getRegistrationCode } from '../api'
import { SUCCESS_MESSAGES, REGISTRATION_CODE_PRODUCT_OPTIONS } from '../constants'
import {
  getRegistrationCodeFormSchema,
  type RegistrationCodeFormValues,
  REGISTRATION_CODE_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformRegistrationCodeToFormDefaults,
} from '../lib'
import type { RegistrationCode } from '../types'
import { useRegistrationCodes } from './registration-codes-provider'

type RegistrationCodesMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: RegistrationCode
}

export function RegistrationCodesMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: RegistrationCodesMutateDrawerProps) {
  const { t } = useTranslation()
  const isUpdate = !!currentRow
  const { triggerRefresh } = useRegistrationCodes()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)

  const form = useForm<RegistrationCodeFormValues>({
    resolver: zodResolver(getRegistrationCodeFormSchema(t)),
    defaultValues: REGISTRATION_CODE_FORM_DEFAULT_VALUES,
  })

  useEffect(() => {
    if (open && isUpdate && currentRow) {
      getRegistrationCode(currentRow.id).then((result) => {
        if (result.success && result.data) {
          form.reset(transformRegistrationCodeToFormDefaults(result.data))
        }
      })
    } else if (open && !isUpdate) {
      form.reset(REGISTRATION_CODE_FORM_DEFAULT_VALUES)
    }
  }, [open, isUpdate, currentRow, form])

  const onSubmit = async (data: RegistrationCodeFormValues) => {
    setIsSubmitting(true)
    try {
      const basePayload = transformFormDataToPayload(data)

      if (isUpdate && currentRow) {
        const result = await updateRegistrationCode({
          ...basePayload,
          id: currentRow.id,
        })
        if (result.success) {
          toast.success(t(SUCCESS_MESSAGES.REGISTRATION_CODE_UPDATED))
          onOpenChange(false)
          triggerRefresh()
        }
      } else {
        const result = await createRegistrationCode(basePayload)
        if (result.success) {
          const count = result.data?.length || 0
          toast.success(
            count > 1
              ? t('Successfully created {{count}} registration codes', {
                  count,
                })
              : t(SUCCESS_MESSAGES.REGISTRATION_CODE_CREATED)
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
              ? t('Update Registration Code')
              : t('Create Registration Code')}
          </SheetTitle>
          <SheetDescription>
            {isUpdate
              ? t('Update the registration code by providing necessary info.')
              : t(
                  'Add new registration code(s) by providing necessary info.'
                )}{' '}
            {t("Click save when you're done.")}
          </SheetDescription>
        </SheetHeader>

        <div className='flex-1 overflow-y-auto px-4 py-4 sm:px-6'>
          <Form {...form}>
            <form
              id='registration-code-form'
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
                      <Input
                        placeholder={t('Enter code name')}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>
                      {t('Optional. If empty, a name is generated from the selected product plan.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='product_key'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Product')}</FormLabel>
                    <Select
                      onValueChange={field.onChange}
                      value={field.value}
                    >
                      <FormControl>
                        <SelectTrigger>
                          <SelectValue placeholder={t('Select product')} />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent>
                        {REGISTRATION_CODE_PRODUCT_OPTIONS.map((option) => (
                          <SelectItem key={option.value} value={option.value}>
                            {option.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <FormDescription>
                      {t('The product this code grants access to.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='plan_key'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Product Plan Key')}</FormLabel>
                    <Select
                      onValueChange={field.onChange}
                      value={field.value}
                    >
                      <FormControl>
                        <SelectTrigger>
                          <SelectValue placeholder={t('Select product plan')} />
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
                      {t('The Miaowu OS plan this registration code grants.')}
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
                <CollapsibleContent className='mt-4 space-y-6'>
              <FormField
                control={form.control}
                name='entitlements_json'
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
                        'Optional override JSON. Empty uses the default entitlements for the selected product plan.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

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
                        onChange={(e) =>
                          field.onChange(Number(e.target.value))
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t('Maximum number of times this code can be used. 0 for unlimited.')}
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
                      <Input
                        placeholder={t('Enter batch number')}
                        {...field}
                      />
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
                      <Input
                        placeholder={t('Enter channel')}
                        {...field}
                      />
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

              {!isUpdate && (
                <FormField
                  control={form.control}
                  name='count'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('一次生成多少个注册码')}</FormLabel>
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
                        {t('建议先小批量测试，例如 10 或 50，确认无误后再批量生成。')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
            </form>
          </Form>
        </div>

        <SheetFooter className='border-t px-4 py-3 sm:px-6'>
          <SheetClose render={<Button variant='outline' />}>
            {t('Cancel')}
          </SheetClose>
          <Button
            type='submit'
            form='registration-code-form'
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
