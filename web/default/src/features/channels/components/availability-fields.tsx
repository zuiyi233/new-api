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
import { useEffect, useRef, useState } from 'react'
import { useFieldArray, type UseFormReturn } from 'react-hook-form'
import { ChevronDown, Clock, Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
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
import type { ChannelFormValues } from '@/features/channels/lib/channel-form'

const WEEKDAYS = [
  { value: 1, label: 'Mon' },
  { value: 2, label: 'Tue' },
  { value: 3, label: 'Wed' },
  { value: 4, label: 'Thu' },
  { value: 5, label: 'Fri' },
  { value: 6, label: 'Sat' },
  { value: 0, label: 'Sun' },
]

interface AvailabilityFieldsProps {
  form: UseFormReturn<ChannelFormValues>
}

/**
 * Local-only channel availability controls, grouped into one collapsible block
 * so the long upstream form keeps its shape: the short cooldown applied after a
 * transient upstream failure, the per-model peak skip list, and the routing
 * schedule. The header summarises what is configured, so a collapsed section
 * still answers "did I set anything here?".
 */
export function AvailabilityFields(props: AvailabilityFieldsProps) {
  const { t } = useTranslation()
  const windows = useFieldArray({
    control: props.form.control,
    name: 'schedule_windows',
  })

  const scheduleWindows = props.form.watch('schedule_windows') ?? []
  const scheduleEnabled = props.form.watch('schedule_enabled') ?? false
  const cooldownSeconds = props.form.watch('cooldown_seconds')

  // Model names come from the channel's own model list: the backend rejects a
  // peak skip entry the channel does not serve, because such a rule could never
  // match a routing ability and would silently do nothing.
  const modelNames = Array.from(
    new Set(
      (props.form.watch('models') ?? '')
        .split(',')
        .map((name) => name.trim())
        .filter(Boolean)
    )
  )
  const peakSkipModels = props.form.watch('peak_skip_models') ?? []

  const configured =
    typeof cooldownSeconds === 'number' ||
    peakSkipModels.length > 0 ||
    scheduleEnabled ||
    scheduleWindows.length > 0

  // Open by default when the channel already uses any of these controls;
  // collapse only on explicit user action so editing never hides live config.
  const [open, setOpen] = useState(configured)
  const userToggled = useRef(false)
  useEffect(() => {
    if (configured && !userToggled.current) {
      setOpen(true)
    }
  }, [configured])

  const summaryParts: string[] = []
  if (peakSkipModels.length > 0) {
    summaryParts.push(
      t('{{count}} models skipped at peak', { count: peakSkipModels.length })
    )
  }
  if (typeof cooldownSeconds === 'number') {
    summaryParts.push(
      cooldownSeconds > 0
        ? t('Cooldown {{seconds}}s', { seconds: cooldownSeconds })
        : t('Cooldown disabled')
    )
  }
  if (scheduleEnabled) {
    // Always show the count: "0 windows" is the honest answer for a channel
    // whose schedule switch is on but has nothing configured yet.
    summaryParts.push(
      t('{{count}} schedule windows', { count: scheduleWindows.length })
    )
  }
  const summary =
    summaryParts.length > 0 ? summaryParts.join(' · ') : t('Nothing configured')

  const toggleDay = (windowIndex: number, day: number) => {
    const current =
      props.form.getValues(`schedule_windows.${windowIndex}.days`) ?? []
    const next = current.includes(day)
      ? current.filter((value) => value !== day)
      : [...current, day]
    props.form.setValue(`schedule_windows.${windowIndex}.days`, next, {
      shouldDirty: true,
    })
  }

  const togglePeakSkip = (model: string) => {
    const next = peakSkipModels.includes(model)
      ? peakSkipModels.filter((name) => name !== model)
      : [...peakSkipModels, model]
    props.form.setValue('peak_skip_models', next, { shouldDirty: true })
  }

  return (
    <Collapsible
      open={open}
      onOpenChange={(next) => {
        userToggled.current = true
        setOpen(next)
      }}
    >
      <CollapsibleTrigger
        render={
          <button
            type='button'
            className='hover:bg-muted/40 border-border/60 flex w-full items-center justify-between rounded-lg border px-3 py-3 text-left transition-colors'
            aria-expanded={open}
          />
        }
      >
        <div className='flex items-start gap-3'>
          <span className='bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-md'>
            <Clock className='h-4 w-4' aria-hidden='true' />
          </span>
          <div className='flex flex-col gap-0.5'>
            <div className='text-[13px] font-semibold'>
              {t('Routing availability')}
            </div>
            <div className='text-muted-foreground text-xs'>{summary}</div>
          </div>
        </div>
        <ChevronDown
          className={cn(
            'text-muted-foreground h-4 w-4 shrink-0 transition-transform',
            open && 'rotate-180'
          )}
          aria-hidden='true'
        />
      </CollapsibleTrigger>

      <CollapsibleContent className='divide-border mt-3 space-y-0 divide-y border-y'>
        <div className='space-y-3 px-4 py-3'>
          <FormField
            control={props.form.control}
            name='cooldown_seconds'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Short cooldown (seconds)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    max={3600}
                    placeholder={t('Inherit global setting')}
                    value={field.value ?? ''}
                    onChange={(event) =>
                      field.onChange(
                        event.target.value === ''
                          ? null
                          : Number(event.target.value)
                      )
                    }
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'After a transient upstream failure this channel stops receiving traffic for the cooldown window. Leave empty to inherit the global value; 0 disables it for this channel. Multi-key channels cool only the failing key.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>

        <div className='space-y-3 px-4 py-3'>
          <div className='space-y-0.5'>
            <FormLabel>{t('Skip during peak')}</FormLabel>
            <p className='text-muted-foreground text-xs'>
              {t(
                'During the peak window these models stop using this channel and are served by the other channels that list the same model name. Models not selected here keep using it.'
              )}
            </p>
            <p className='text-muted-foreground text-xs'>
              {t(
                'The peak window itself is shared: it is configured under System Settings → Billing → Peak window, and billing reads the same window.'
              )}
            </p>
          </div>

          {modelNames.length === 0 ? (
            <p className='text-muted-foreground text-xs'>
              {t('Add models to this channel first.')}
            </p>
          ) : (
            <>
              <div className='flex max-h-40 flex-wrap gap-1 overflow-y-auto'>
                {modelNames.map((model) => (
                  <Button
                    key={model}
                    type='button'
                    size='sm'
                    variant={
                      peakSkipModels.includes(model) ? 'default' : 'outline'
                    }
                    onClick={() => togglePeakSkip(model)}
                  >
                    {model}
                  </Button>
                ))}
              </div>
              <div className='flex items-center justify-between'>
                <p className='text-muted-foreground text-xs'>
                  {t('Skipped models: {{count}}', {
                    count: peakSkipModels.length,
                  })}
                </p>
                {peakSkipModels.length > 0 && (
                  <Button
                    type='button'
                    size='sm'
                    variant='ghost'
                    onClick={() =>
                      props.form.setValue('peak_skip_models', [], {
                        shouldDirty: true,
                      })
                    }
                  >
                    {t('Clear')}
                  </Button>
                )}
              </div>
            </>
          )}
        </div>

        <div className='space-y-3 px-4 py-3'>
          <FormField
            control={props.form.control}
            name='schedule_enabled'
            render={({ field }) => (
              <FormItem className='flex items-center justify-between'>
                <div className='space-y-0.5'>
                  <FormLabel>{t('Availability schedule')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Outside these windows the channel stays enabled but is skipped when routing'
                    )}
                  </FormDescription>
                </div>
                <FormControl>
                  <Switch
                    checked={field.value ?? false}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </FormItem>
            )}
          />

          {props.form.watch('schedule_enabled') && (
            <>
              <FormField
                control={props.form.control}
                name='schedule_timezone'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Schedule timezone')}</FormLabel>
                    <FormControl>
                      <TimezoneSelect
                        value={field.value ?? ''}
                        onChange={field.onChange}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              {windows.fields.length === 0 && (
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'No windows yet. Without a window the channel is always available.'
                  )}
                </p>
              )}

              {windows.fields.map((window, windowIndex) => (
                <div
                  key={window.id}
                  className='space-y-2 rounded-md border p-3'
                >
                  <div className='flex flex-wrap gap-1'>
                    {WEEKDAYS.map((weekday) => {
                      const selected = (
                        props.form.watch(
                          `schedule_windows.${windowIndex}.days`
                        ) ?? []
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
                      {...props.form.register(
                        `schedule_windows.${windowIndex}.start`
                      )}
                    />
                    <span className='text-muted-foreground text-sm'>-</span>
                    <Input
                      type='time'
                      className='w-32'
                      {...props.form.register(
                        `schedule_windows.${windowIndex}.end`
                      )}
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
            </>
          )}
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
}
