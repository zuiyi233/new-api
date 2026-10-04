import { useEffect, useRef } from 'react'
import * as z from 'zod'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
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
import { Switch } from '@/components/ui/switch'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'

const createConcurrencySchema = (_t: (key: string) => string) =>
  z.object({
    RelayConcurrencyEnabled: z.boolean(),
    GlobalDefaultConcurrency: z.number().min(1).max(2147483647),
    ConcurrencyCodeOverridePolicy: z.string(),
    ConcurrencyCounterTtlSeconds: z.number().min(1).max(86400),
    ConcurrencyQueueWaitMs: z.number().min(1).max(60000),
  })

type ConcurrencyFormValues = z.infer<ReturnType<typeof createConcurrencySchema>>

type ConcurrencySectionProps = {
  defaultValues: ConcurrencyFormValues
}

export function ConcurrencySection({ defaultValues }: ConcurrencySectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  // Diff baseline: initial / last-saved values. Never diff against the
  // per-render `defaultValues` prop — the parent recreates it on every render.
  const savedValuesRef = useRef(defaultValues)

  const concurrencySchema = createConcurrencySchema(t)

  const form = useForm<ConcurrencyFormValues>({
    resolver: zodResolver(concurrencySchema),
    mode: 'onChange',
    defaultValues,
  })

  useResetForm(form, defaultValues)

  useEffect(() => {
    // Sync the baseline only when incoming defaults' content actually changed
    // (server refetch), not on mere reference recreation.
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
      await updateOption.mutateAsync({ key, value: values[key] ?? '' })
    }

    savedValuesRef.current = values
  }

  // 延迟到事件回调内再创建提交处理器：render 期把读 ref 的 onSubmit 传入
  // form.handleSubmit 调用会触发 react-hooks/refs。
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
            name='RelayConcurrencyEnabled'
            render={({ field }) => (
              <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                <div className='space-y-0.5'>
                  <FormLabel className='text-base'>
                    {t('Enable user concurrency limit')}
                  </FormLabel>
                  <FormDescription>
                    {t(
                      'Limit the number of concurrent requests per user'
                    )}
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
              name='GlobalDefaultConcurrency'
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
                          field.onChange(parseInt(e.target.value) || 1)
                        }
                      />
                      <span className='text-muted-foreground text-sm'>
                        {t('slots')}
                      </span>
                    </div>
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Default concurrency limit when no user override is set'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='ConcurrencyCodeOverridePolicy'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Redemption code override policy')}</FormLabel>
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
              name='ConcurrencyCounterTtlSeconds'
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
                          field.onChange(parseInt(e.target.value) || 1)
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
              name='ConcurrencyQueueWaitMs'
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
                          field.onChange(parseInt(e.target.value) || 1)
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
