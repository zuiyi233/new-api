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
import { useEffect, useMemo, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { Button } from '@/components/ui/button'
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
import { Switch } from '@/components/ui/switch'
import { SettingsSection } from '../lib/settings-section'
import { useResetForm } from '@/features/system-settings/hooks/use-reset-form'
import {
  getOptionValue,
  useSystemOptions,
} from '@/features/system-settings/hooks/use-system-options'
import { useUpdateOption } from '@/features/system-settings/hooks/use-update-option'

const OPTION_KEYS = {
  enabled: 'concurrency.enabled',
  globalDefaultConcurrency: 'concurrency.global_default_concurrency',
  codeOverridePolicy: 'concurrency.code_override_policy',
  counterTtlSeconds: 'concurrency.counter_ttl_seconds',
  queueWaitMs: 'concurrency.queue_wait_ms',
} as const

const DEFAULT_OPTIONS = {
  [OPTION_KEYS.enabled]: false,
  [OPTION_KEYS.globalDefaultConcurrency]: 2,
  [OPTION_KEYS.codeOverridePolicy]: 'max',
  [OPTION_KEYS.counterTtlSeconds]: 600,
  [OPTION_KEYS.queueWaitMs]: 5000,
}

const createConcurrencySchema = (_t: (key: string) => string) =>
  z.object({
    enabled: z.boolean(),
    globalDefaultConcurrency: z.number().min(1).max(2147483647),
    codeOverridePolicy: z.enum(['max', 'latest']),
    counterTtlSeconds: z.number().min(1).max(86400),
    queueWaitMs: z.number().min(1).max(60000),
  })

type ConcurrencyFormValues = z.infer<ReturnType<typeof createConcurrencySchema>>

function buildFormValues(raw: Record<string, string | number | boolean>): ConcurrencyFormValues {
  const policy = String(raw[OPTION_KEYS.codeOverridePolicy] ?? 'max')
  return {
    enabled: Boolean(raw[OPTION_KEYS.enabled]),
    globalDefaultConcurrency: Number(raw[OPTION_KEYS.globalDefaultConcurrency]) || 2,
    codeOverridePolicy: policy === 'latest' ? 'latest' : 'max',
    counterTtlSeconds: Number(raw[OPTION_KEYS.counterTtlSeconds]) || 600,
    queueWaitMs: Number(raw[OPTION_KEYS.queueWaitMs]) || 5000,
  }
}

export function ConcurrencySettingsSection() {
  const { t } = useTranslation()
  const { data } = useSystemOptions()
  const updateOption = useUpdateOption()
  const optionValues = useMemo(
    () => getOptionValue(data?.data, DEFAULT_OPTIONS),
    [data?.data]
  )
  const defaultValues = useMemo(
    () => buildFormValues(optionValues),
    [optionValues]
  )
  const savedValuesRef = useRef(defaultValues)

  const concurrencySchema = createConcurrencySchema(t)
  const form = useForm<ConcurrencyFormValues>({
    resolver: zodResolver(concurrencySchema),
    mode: 'onChange',
    defaultValues,
  })

  useResetForm(form, defaultValues)

  useEffect(() => {
    const serialized = JSON.stringify(defaultValues)
    if (serialized === JSON.stringify(savedValuesRef.current)) return
    savedValuesRef.current = defaultValues
  }, [defaultValues])

  const onSubmit = async (values: ConcurrencyFormValues) => {
    const updates = (
      Object.keys(values) as Array<keyof ConcurrencyFormValues>
    ).filter((key) => values[key] !== savedValuesRef.current[key])

    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const key of updates) {
      await updateOption.mutateAsync({
        key: OPTION_KEYS[key],
        value: values[key],
      })
    }

    savedValuesRef.current = values
  }

  const handleSave = (
    ...args: Parameters<ReturnType<typeof form.handleSubmit>>
  ) => {
    void form.handleSubmit(onSubmit)(...args)
  }

  return (
    <SettingsSection
      title={t('User Concurrency Limit')}
      description={t(
        'Configure per-user concurrent request limits to manage system load.'
      )}
    >
      <Form {...form}>
        <form onSubmit={handleSave} className='space-y-6'>
          <FormField
            control={form.control}
            name='enabled'
            render={({ field }) => (
              <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                <div className='space-y-0.5'>
                  <FormLabel className='text-base'>
                    {t('Enable user concurrency limit')}
                  </FormLabel>
                  <FormDescription>
                    {t('Limit the number of concurrent requests per user')}
                  </FormDescription>
                </div>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </FormItem>
            )}
          />

          <div className='grid gap-4 md:grid-cols-3'>
            <FormField
              control={form.control}
              name='globalDefaultConcurrency'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Global default concurrency')}</FormLabel>
                  <FormControl>
                    <div className='flex items-center gap-2'>
                      <Input
                        type='number'
                        min={1}
                        max={2147483647}
                        step={1}
                        {...field}
                        onChange={(e) =>
                          field.onChange(Number.parseInt(e.target.value) || 1)
                        }
                      />
                      <span className='text-muted-foreground text-sm'>
                        {t('slots')}
                      </span>
                    </div>
                  </FormControl>
                  <FormDescription>
                    {t('Default concurrency limit when no user override is set')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='codeOverridePolicy'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Redemption code override policy')}</FormLabel>
                  <Select onValueChange={field.onChange} value={field.value}>
                    <FormControl>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      <SelectItem value='max'>
                        {t('Take maximum (max)')}
                      </SelectItem>
                      <SelectItem value='latest'>
                        {t('Take latest (latest)')}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                  <FormDescription>
                    {t(
                      'Policy when a user has multiple override-type concurrency codes'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='counterTtlSeconds'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Concurrency counter TTL')}</FormLabel>
                  <FormControl>
                    <div className='flex items-center gap-2'>
                      <Input
                        type='number'
                        min={1}
                        max={86400}
                        step={1}
                        {...field}
                        onChange={(e) =>
                          field.onChange(Number.parseInt(e.target.value) || 1)
                        }
                      />
                      <span className='text-muted-foreground text-sm'>
                        {t('seconds')}
                      </span>
                    </div>
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Keep-alive duration for concurrency slots (recommended: 60–600s)'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='queueWaitMs'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Queue wait timeout')}</FormLabel>
                  <FormControl>
                    <div className='flex items-center gap-2'>
                      <Input
                        type='number'
                        min={1}
                        max={60000}
                        step={1}
                        {...field}
                        onChange={(e) =>
                          field.onChange(Number.parseInt(e.target.value) || 1)
                        }
                      />
                      <span className='text-muted-foreground text-sm'>
                        {t('ms')}
                      </span>
                    </div>
                  </FormControl>
                  <FormDescription>
                    {t(
                      'How long a request waits in queue before returning 429 when concurrency is full'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          <Button type='submit' disabled={updateOption.isPending}>
            {updateOption.isPending
              ? t('Saving...')
              : t('Save concurrency settings')}
          </Button>
        </form>
      </Form>
    </SettingsSection>
  )
}
