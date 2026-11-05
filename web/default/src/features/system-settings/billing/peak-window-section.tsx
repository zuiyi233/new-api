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
import { useEffect } from 'react'
import * as z from 'zod'
import { useFieldArray, useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { toIntlLocale } from '@/i18n/languages'
import { Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { isPeakAt, summarizeWindows, type PeakWindow } from '@/lib/peak-window'
import { formatTimeInTimezone, timezoneLabel } from '@/lib/timezone'
import { useNow } from '@/hooks/use-now'
import { Badge } from '@/components/ui/badge'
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
import { TimezoneSelect } from '@/components/timezone-select'
import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const WEEKDAYS = [
  { value: 1, label: 'Mon' },
  { value: 2, label: 'Tue' },
  { value: 3, label: 'Wed' },
  { value: 4, label: 'Thu' },
  { value: 5, label: 'Fri' },
  { value: 6, label: 'Sat' },
  { value: 0, label: 'Sun' },
]

const peakSchema = z.object({
  enabled: z.boolean(),
  timezone: z.string().min(1),
  windows: z.array(
    z.object({
      days: z.array(z.number().int().min(0).max(6)),
      start: z.string(),
      end: z.string(),
    })
  ),
})

type PeakFormValues = z.infer<typeof peakSchema>

type PeakWindowSectionProps = {
  defaultEnabled: boolean
  defaultTimezone: string
  defaultWindows: string
}

function parseWindows(raw: string): PeakFormValues['windows'] {
  try {
    const parsed = JSON.parse(raw || '[]')
    if (!Array.isArray(parsed)) {
      return []
    }
    return parsed
      .filter((window) => window && typeof window === 'object')
      .map((window) => ({
        days: Array.isArray(window.days)
          ? window.days.filter(
              (day: unknown): day is number => typeof day === 'number'
            )
          : [],
        start: typeof window.start === 'string' ? window.start : '09:00',
        end: typeof window.end === 'string' ? window.end : '18:00',
      }))
  } catch {
    return []
  }
}

/**
 * Peak window configuration shared by channel routing and the billing `peak()`
 * helper. A channel is skipped for a model only while this window is active, so
 * the window is the single source of truth for "is it peak right now".
 *
 * The panel reads the form (not the saved options) and shows the resulting
 * verdict for the current minute, because "am I inside my own window right now"
 * is the only question an operator asks while editing it.
 */
export function PeakWindowSection(props: PeakWindowSectionProps) {
  const { t, i18n } = useTranslation()
  const updateOption = useUpdateOption()
  const now = useNow()
  const locale = toIntlLocale(i18n.language)
  const form = useForm<PeakFormValues>({
    resolver: zodResolver(peakSchema),
    defaultValues: {
      enabled: props.defaultEnabled,
      timezone: props.defaultTimezone,
      windows: parseWindows(props.defaultWindows),
    },
  })
  const windows = useFieldArray({ control: form.control, name: 'windows' })

  useEffect(() => {
    form.reset({
      enabled: props.defaultEnabled,
      timezone: props.defaultTimezone,
      windows: parseWindows(props.defaultWindows),
    })
  }, [props.defaultEnabled, props.defaultTimezone, props.defaultWindows, form])

  const watchedEnabled = form.watch('enabled')
  const watchedTimezone = form.watch('timezone')
  const watchedWindows = (form.watch('windows') ?? []) as PeakWindow[]
  const peakNow = isPeakAt(
    {
      enabled: watchedEnabled,
      timezone: watchedTimezone,
      windows: watchedWindows,
    },
    now
  )

  const toggleDay = (windowIndex: number, day: number) => {
    const current = form.getValues(`windows.${windowIndex}.days`) ?? []
    const next = current.includes(day)
      ? current.filter((value) => value !== day)
      : [...current, day]
    form.setValue(`windows.${windowIndex}.days`, next, { shouldDirty: true })
  }

  const onSubmit = async (values: PeakFormValues) => {
    const windowsJSON = JSON.stringify(values.windows ?? [])
    const unchanged =
      values.enabled === props.defaultEnabled &&
      values.timezone === props.defaultTimezone &&
      windowsJSON === JSON.stringify(parseWindows(props.defaultWindows))
    if (unchanged) {
      toast.info(t('No changes to save'))
      return
    }
    // One option per request: the backend validates the timezone and the
    // windows individually and rejects a value it cannot parse.
    await updateOption.mutateAsync({
      key: 'peak_setting.enabled',
      value: values.enabled,
    })
    await updateOption.mutateAsync({
      key: 'peak_setting.timezone',
      value: values.timezone,
    })
    await updateOption.mutateAsync({
      key: 'peak_setting.windows',
      value: windowsJSON,
    })
  }

  return (
    <SettingsSection
      title={t('Peak window')}
      description={t(
        'Channels configured to skip peak stop serving the listed models while this window is active; billing expressions can read the same window through peak().'
      )}
    >
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
            saveLabel='Save peak window'
          />

          <FormField
            control={form.control}
            name='enabled'
            render={({ field }) => (
              <FormItem className='flex items-center justify-between'>
                <div className='space-y-0.5'>
                  <FormLabel>{t('Enable peak window')}</FormLabel>
                  <FormDescription>
                    {t(
                      'When disabled no channel is skipped and peak() is always false.'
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

          <div className='space-y-1 rounded-md border px-3 py-2'>
            <div className='flex flex-wrap items-center gap-2 text-xs'>
              <Badge variant={peakNow ? 'default' : 'secondary'}>
                {peakNow ? t('Peak now') : t('Off-peak now')}
              </Badge>
              <span className='text-muted-foreground'>
                {timezoneLabel(watchedTimezone, locale, now)} ·{' '}
                {formatTimeInTimezone(now, watchedTimezone, locale)}
              </span>
            </div>
            <p className='text-muted-foreground text-xs'>
              {watchedWindows.length === 0
                ? t('No windows configured, so nothing counts as peak.')
                : t('Configured window: {{summary}}', {
                    summary: summarizeWindows(watchedWindows, t),
                  })}
            </p>
            {!watchedEnabled && (
              <p className='text-muted-foreground text-xs'>
                {t('Peak window is disabled, so nothing counts as peak.')}
              </p>
            )}
          </div>

          <FormField
            control={form.control}
            name='timezone'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Peak timezone')}</FormLabel>
                <FormControl>
                  <TimezoneSelect
                    value={field.value}
                    onChange={field.onChange}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          {windows.fields.length === 0 && (
            <p className='text-muted-foreground text-xs'>
              {t('No windows yet. Without a window nothing counts as peak.')}
            </p>
          )}

          {windows.fields.map((window, windowIndex) => (
            <div key={window.id} className='space-y-2 rounded-md border p-3'>
              <div className='flex flex-wrap gap-1'>
                {WEEKDAYS.map((weekday) => {
                  const selected = (
                    form.watch(`windows.${windowIndex}.days`) ?? []
                  ).includes(weekday.value)
                  return (
                    <Button
                      key={weekday.value}
                      type='button'
                      size='sm'
                      variant={selected ? 'default' : 'outline'}
                      onClick={() => toggleDay(windowIndex, weekday.value)}
                    >
                      {t(weekday.label)}
                    </Button>
                  )
                })}
              </div>
              <div className='flex items-center gap-2'>
                <Input
                  type='time'
                  className='w-32'
                  {...form.register(`windows.${windowIndex}.start`)}
                />
                <span className='text-muted-foreground text-sm'>-</span>
                <Input
                  type='time'
                  className='w-32'
                  {...form.register(`windows.${windowIndex}.end`)}
                />
                <Button
                  type='button'
                  size='icon'
                  variant='ghost'
                  aria-label={t('Remove window')}
                  onClick={() => windows.remove(windowIndex)}
                >
                  <Trash2 className='h-4 w-4' />
                </Button>
              </div>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'No weekday selected means every day. A start later than the end wraps midnight.'
                )}
              </p>
            </div>
          ))}

          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() =>
              windows.append({ days: [], start: '09:00', end: '18:00' })
            }
          >
            <Plus className='mr-1 h-4 w-4' />
            {t('Add window')}
          </Button>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
