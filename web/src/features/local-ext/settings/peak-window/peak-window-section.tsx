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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { useEffect, useMemo } from 'react'
import { useFieldArray, useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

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
import { SettingsForm } from '@/features/system-settings/components/settings-form-layout'
import { SettingsPageFormActions } from '@/features/system-settings/components/settings-page-context'
import { SettingsSection } from '../lib/settings-section'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import { isPeakAt, summarizeWindows, type PeakWindow } from '../lib/peak-window'
import { formatTimeInTimezone, timezoneLabel } from '../lib/timezone'
import { TimezoneSelect } from '../lib/timezone-select'
import { useNow } from '../lib/use-now'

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

type PeakSetting = {
  enabled: boolean
  timezone: string
  windows: PeakWindow[]
}

type PeakSettingResponse = {
  success: boolean
  message?: string
  data?: PeakSetting
}

const PEAK_SETTING_QUERY_KEY = ['ext-peak-setting'] as const

function parseWindows(raw: PeakWindow[] | string | undefined): PeakFormValues['windows'] {
  let parsed: unknown = raw
  if (typeof raw === 'string') {
    try {
      parsed = JSON.parse(raw || '[]')
    } catch {
      return []
    }
  }
  if (!Array.isArray(parsed)) {
    return []
  }
  return parsed
    .filter((window): window is Record<string, unknown> => Boolean(window) && typeof window === 'object')
    .map((window) => ({
      days: Array.isArray(window.days)
        ? window.days.filter((day: unknown): day is number => typeof day === 'number')
        : [],
      start: typeof window.start === 'string' ? window.start : '09:00',
      end: typeof window.end === 'string' ? window.end : '18:00',
    }))
}

async function fetchPeakSetting(): Promise<PeakSetting> {
  const res = await api.get<PeakSettingResponse>(
    '/api/ext/channel-policy/peak-setting'
  )
  return requireServerSuccess(res.data).data ?? {
    enabled: false,
    timezone: 'Asia/Shanghai',
    windows: [],
  }
}

async function savePeakSetting(values: PeakFormValues): Promise<PeakSetting> {
  const res = await api.put<PeakSettingResponse>(
    '/api/ext/channel-policy/peak-setting',
    values
  )
  return requireServerSuccess(res.data).data ?? values
}

export function PeakWindowSection() {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const now = useNow()
  const locale = toIntlLocale(i18n.language)

  const settingQuery = useQuery({
    queryKey: PEAK_SETTING_QUERY_KEY,
    queryFn: fetchPeakSetting,
  })
  const saveMutation = useMutation({
    mutationFn: savePeakSetting,
    onSuccess: (saved) => {
      queryClient.setQueryData(PEAK_SETTING_QUERY_KEY, saved)
      queryClient.invalidateQueries({ queryKey: ['system-options'] })
      toast.success(t('Setting updated successfully'))
    },
  })

  const defaultValues = useMemo<PeakFormValues>(
    () => ({
      enabled: settingQuery.data?.enabled ?? false,
      timezone: settingQuery.data?.timezone || 'Asia/Shanghai',
      windows: parseWindows(settingQuery.data?.windows),
    }),
    [settingQuery.data]
  )

  const form = useForm<PeakFormValues>({
    resolver: zodResolver(peakSchema),
    defaultValues,
  })
  const windows = useFieldArray({ control: form.control, name: 'windows' })

  useEffect(() => {
    if (!settingQuery.data) return
    form.reset(defaultValues)
  }, [defaultValues, form, settingQuery.data])

  const watchedEnabled = useWatch({ control: form.control, name: 'enabled' })
  const watchedTimezone = useWatch({ control: form.control, name: 'timezone' })
  const watchedWindows = (useWatch({
    control: form.control,
    name: 'windows',
  }) ?? []) as PeakWindow[]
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
      values.enabled === defaultValues.enabled &&
      values.timezone === defaultValues.timezone &&
      windowsJSON === JSON.stringify(defaultValues.windows)
    if (unchanged) {
      toast.info(t('No changes to save'))
      return
    }
    await saveMutation.mutateAsync(values)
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
            isSaving={saveMutation.isPending}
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
                    watchedWindows[windowIndex]?.days ?? []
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
