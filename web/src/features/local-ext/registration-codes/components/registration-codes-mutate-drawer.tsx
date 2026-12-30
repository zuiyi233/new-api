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
import { useMutation, useQuery } from '@tanstack/react-query'
import { ChevronDown } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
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
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'
import { addTimeToDate } from '@/lib/time'

import {
  createRegistrationCode,
  getRegistrationCode,
  updateRegistrationCode,
} from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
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

export function RegistrationCodesMutateDrawer(
  props: RegistrationCodesMutateDrawerProps
) {
  const { t } = useTranslation()
  const isUpdate = Boolean(props.currentRow)
  const { triggerRefresh } = useRegistrationCodes()
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const schema = useMemo(() => getRegistrationCodeFormSchema(t), [t])

  const form = useForm<RegistrationCodeFormValues>({
    resolver: zodResolver(schema),
    defaultValues: REGISTRATION_CODE_FORM_DEFAULT_VALUES,
  })

  const { data: detail, isFetching: detailFetching } = useQuery({
    queryKey: [
      'local-ext',
      'registration-code-detail',
      props.currentRow?.id,
    ],
    queryFn: async () => {
      if (!props.currentRow) return null
      const result = await getRegistrationCode(props.currentRow.id)
      if (!result.success) {
        throw createServerError(result, t(ERROR_MESSAGES.LOAD_FAILED))
      }
      return result.data ?? null
    },
    enabled: props.open && isUpdate && Boolean(props.currentRow),
  })

  useEffect(() => {
    if (detail) {
      form.reset(transformRegistrationCodeToFormDefaults(detail))
    }
  }, [detail, form])

  const mutation = useMutation({
    mutationFn: async (values: RegistrationCodeFormValues) => {
      const basePayload = transformFormDataToPayload(values)
      if (isUpdate && props.currentRow) {
        const result = await updateRegistrationCode({
          ...basePayload,
          id: props.currentRow.id,
        })
        if (!result.success) {
          throw createServerError(result, t(ERROR_MESSAGES.UPDATE_FAILED))
        }
        return 0
      }
      const result = await createRegistrationCode(basePayload)
      if (!result.success) {
        throw createServerError(result, t(ERROR_MESSAGES.CREATE_FAILED))
      }
      return result.data?.length || 0
    },
    onSuccess: (count) => {
      if (isUpdate) {
        toast.success(t(SUCCESS_MESSAGES.REGISTRATION_CODE_UPDATED))
      } else {
        toast.success(
          count > 1
            ? t('Successfully created {{count}} registration codes', { count })
            : t(SUCCESS_MESSAGES.REGISTRATION_CODE_CREATED)
        )
      }
      props.onOpenChange(false)
      triggerRefresh()
    },
    onError: (error) => {
      handleServerError(
        error,
        t(isUpdate ? ERROR_MESSAGES.UPDATE_FAILED : ERROR_MESSAGES.CREATE_FAILED)
      )
    },
  })

  const handleSetExpiry = (months: number, days: number, hours: number) => {
    form.setValue('expires_at', addTimeToDate(months, days, hours))
  }

  const onSubmit = (values: RegistrationCodeFormValues) => {
    if (isUpdate && !detail) return
    mutation.mutate(values)
  }

  const submitDisabled =
    mutation.isPending || detailFetching || (isUpdate && !detail)
  let submitLabel = t('Create')
  if (mutation.isPending) {
    submitLabel = t('Saving...')
  } else if (isUpdate) {
    submitLabel = t('Update')
  }

  return (
    <Sheet open={props.open} onOpenChange={props.onOpenChange}>
      <SheetContent
        className={sideDrawerContentClassName('sm:max-w-[600px]')}
      >
        <SheetHeader className={sideDrawerHeaderClassName()}>
          <SheetTitle>
            {isUpdate
              ? t('Update Registration Code')
              : t('Create Registration Code')}
          </SheetTitle>
          <SheetDescription>
            {isUpdate
              ? t('Update the registration code by providing necessary info.')
              : t('Add new registration code(s) by providing necessary info.')}{' '}
            {t("Click save when you're done.")}
          </SheetDescription>
        </SheetHeader>

        <Form {...form}>
          <form
            id='registration-code-form'
            onSubmit={form.handleSubmit(onSubmit)}
            className={sideDrawerFormClassName()}
            aria-busy={detailFetching}
          >
            <fieldset
              disabled={detailFetching || mutation.isPending}
              className='contents'
            >
              <SideDrawerSection>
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
                        {t(
                          'Optional. If empty, a name is generated automatically.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <Collapsible
                  open={advancedOpen}
                  onOpenChange={setAdvancedOpen}
                >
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
                              onChange={(event) =>
                                field.onChange(Number(event.target.value) || 0)
                              }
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

                {!isUpdate ? (
                  <FormField
                    control={form.control}
                    name='count'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Number of codes to generate')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            max={1000}
                            placeholder={t('Enter count')}
                            {...field}
                            onChange={(event) =>
                              field.onChange(Number(event.target.value))
                            }
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'We recommend testing with a small batch such as 10 or 50 before generating a large batch.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                ) : null}
              </SideDrawerSection>
            </fieldset>
          </form>
        </Form>

        <SheetFooter className={sideDrawerFooterClassName()}>
          <SheetClose render={<Button type='button' variant='outline' />}>
            {t('Cancel')}
          </SheetClose>
          <Button
            type='submit'
            form='registration-code-form'
            disabled={submitDisabled}
          >
            {submitLabel}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
