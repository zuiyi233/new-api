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
import { useEffect, useMemo, useRef, useState } from 'react'
import * as z from 'zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Input } from '@/components/ui/input'
import { getChannels, updateChannel } from '@/features/channels/api'
import { CHANNEL_STATUS } from '@/features/channels/constants'
import {
  channelsQueryKeys,
  getChannelTypeLabel,
  parseChannelSettings,
} from '@/features/channels/lib'
import type { Channel } from '@/features/channels/types'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'

const sensitiveSchema = z.object({
  CheckSensitiveEnabled: z.boolean(),
  CheckSensitiveOnPromptEnabled: z.boolean(),
  CheckSensitiveOnCompletionEnabled: z.boolean(),
  StopOnSensitiveEnabled: z.boolean(),
  StreamCacheQueueLength: z.number().int().min(0).max(100),
  SensitiveIgnoreCase: z.boolean(),
  SensitiveIgnoreWhitespace: z.boolean(),
  SensitiveIgnorePunctuation: z.boolean(),
  SensitiveNormalizeWidth: z.boolean(),
  SensitiveRemoveZeroWidth: z.boolean(),
  SensitiveCollapseRepeatedChars: z.boolean(),
  SensitiveMaxRepeatedChars: z.number().int().min(1).max(10),
  SensitiveNormalizeLeet: z.boolean(),
  SensitiveSimilarityThreshold: z.number().int().min(0).max(100),
  SensitiveSimilarityMinLength: z.number().int().min(1).max(50),
  SensitiveRegexEnabled: z.boolean(),
  SensitiveRegexPatterns: z.string().optional(),
  SensitiveWords: z.string().optional(),
  UpstreamMarketingDomains: z.string().optional(),
  UpstreamMarketingKeywords: z.string().optional(),
  UpstreamTransientKeywords: z.string().optional(),
})

type SensitiveFormValues = z.infer<typeof sensitiveSchema>

type SensitiveWordsSectionProps = {
  defaultValues: SensitiveFormValues
}

const enabledSensitiveChannelsQueryKey = [
  ...channelsQueryKeys.lists(),
  'sensitive-output-enabled',
] as const

async function fetchEnabledChannels(): Promise<Channel[]> {
  const pageSize = 500
  const channels: Channel[] = []
  let page = 1
  let total: number

  do {
    const response = await getChannels({
      p: page,
      page_size: pageSize,
      status: 'enabled',
      id_sort: true,
    })

    const data = response.data
    if (!response.success || !data) break

    channels.push(...data.items)
    total = data.total
    page += 1
  } while (channels.length < total)

  return channels
}

function isCompletionInspectionEnabled(channel: Channel): boolean {
  return (
    parseChannelSettings(channel.setting).completion_sensitive_check_enabled ===
    true
  )
}

function buildChannelSetting(
  channel: Channel,
  completionSensitiveCheckEnabled: boolean
): string {
  return JSON.stringify({
    ...parseChannelSettings(channel.setting),
    completion_sensitive_check_enabled: completionSensitiveCheckEnabled,
  })
}

export function SensitiveWordsSection({
  defaultValues,
}: SensitiveWordsSectionProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()
  const [selectedChannelIds, setSelectedChannelIds] = useState<Set<number>>(
    () => new Set()
  )
  const form = useForm<SensitiveFormValues>({
    resolver: zodResolver(sensitiveSchema),
    defaultValues,
  })
  // Diff baseline: initial / last-saved values. Never diff against the
  // per-render `defaultValues` prop — the parent recreates it on every render.
  const savedValuesRef = useRef(defaultValues)
  const regexPatterns = form.watch('SensitiveRegexPatterns')

  const enabledChannelsQuery = useQuery({
    queryKey: enabledSensitiveChannelsQueryKey,
    queryFn: fetchEnabledChannels,
  })

  const enabledChannels = useMemo(
    () => enabledChannelsQuery.data ?? [],
    [enabledChannelsQuery.data]
  )

  useEffect(() => {
    setSelectedChannelIds(
      new Set(
        enabledChannels
          .filter((channel) => isCompletionInspectionEnabled(channel))
          .map((channel) => channel.id)
      )
    )
  }, [enabledChannels])

  useResetForm(form, defaultValues)

  useEffect(() => {
    // Sync the baseline only when incoming defaults' content actually changed
    // (server refetch), not on mere reference recreation.
    const serialized = JSON.stringify(defaultValues)
    if (serialized === JSON.stringify(savedValuesRef.current)) return
    savedValuesRef.current = defaultValues
  }, [defaultValues])

  useEffect(() => {
    if (regexPatterns?.trim() && !form.getValues('SensitiveRegexEnabled')) {
      form.setValue('SensitiveRegexEnabled', true, { shouldDirty: true })
    }
  }, [form, regexPatterns])

  const enabledChannelIds = useMemo(
    () => enabledChannels.map((channel) => channel.id),
    [enabledChannels]
  )

  const selectedCount = selectedChannelIds.size
  const allEnabledChannelsSelected =
    enabledChannels.length > 0 && selectedCount === enabledChannels.length
  const someEnabledChannelsSelected =
    selectedCount > 0 && selectedCount < enabledChannels.length

  const toggleChannel = (channelId: number, checked: boolean) => {
    setSelectedChannelIds((current) => {
      const next = new Set(current)
      if (checked) {
        next.add(channelId)
      } else {
        next.delete(channelId)
      }
      return next
    })
  }

  const toggleAllChannels = (checked: boolean) => {
    setSelectedChannelIds(checked ? new Set(enabledChannelIds) : new Set())
  }

  const updateChannelSelection = useMutation({
    mutationFn: async () => {
      const selected = new Set(selectedChannelIds)
      const changedChannels = enabledChannels.filter(
        (channel) =>
          isCompletionInspectionEnabled(channel) !== selected.has(channel.id)
      )

      await Promise.all(
        changedChannels.map((channel) =>
          updateChannel(channel.id, {
            setting: buildChannelSetting(channel, selected.has(channel.id)),
          })
        )
      )

      return changedChannels.length
    },
    onSuccess: async (count) => {
      await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.all })
      toast.success(
        t('Updated output inspection for {{count}} channel(s)', { count })
      )
    },
    onError: () => {
      toast.error(t('Failed to update channel output inspection'))
    },
  })

  const onSubmit = async (values: SensitiveFormValues) => {
    const updates = (
      Object.keys(values) as Array<keyof SensitiveFormValues>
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

  return (
    <SettingsSection
      title={t('Sensitive Words')}
      description={t('Configure keyword filtering for prompts and responses.')}
    >
      <Form {...form}>
        <form onSubmit={form.handleSubmit(onSubmit)} className='space-y-6'>
          <div className='space-y-4'>
            <FormField
              control={form.control}
              name='CheckSensitiveEnabled'
              render={({ field }) => (
                <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                  <div className='space-y-0.5'>
                    <FormLabel className='text-base'>
                      {t('Enable filtering')}
                    </FormLabel>
                    <FormDescription>
                      {t(
                        'Blocks messages when sensitive keywords are detected.'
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

            <FormField
              control={form.control}
              name='CheckSensitiveOnPromptEnabled'
              render={({ field }) => (
                <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                  <div className='space-y-0.5'>
                    <FormLabel className='text-base'>
                      {t('Inspect user prompts')}
                    </FormLabel>
                    <FormDescription>
                      {t(
                        'When enabled, prompts are scanned before reaching upstream models.'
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

            <FormField
              control={form.control}
              name='CheckSensitiveOnCompletionEnabled'
              render={({ field }) => (
                <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                  <div className='space-y-0.5'>
                    <FormLabel className='text-base'>
                      {t('Inspect model outputs')}
                    </FormLabel>
                    <FormDescription>
                      {t(
                        'When enabled, only channels with output inspection enabled will scan completion content.'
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

            <FormField
              control={form.control}
              name='StopOnSensitiveEnabled'
              render={({ field }) => (
                <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                  <div className='space-y-0.5'>
                    <FormLabel className='text-base'>
                      {t('Stop on sensitive output')}
                    </FormLabel>
                    <FormDescription>
                      {t(
                        'Stop and return an upstream error when output keywords are detected. Keep this enabled for supplier notice filtering.'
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
          </div>

          <FormField
            control={form.control}
            name='StreamCacheQueueLength'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Streaming inspection cache')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    max={100}
                    value={field.value}
                    onChange={(event) =>
                      field.onChange(Number(event.target.value))
                    }
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Number of streaming chunks to hold before sending. Output inspection always holds at least 1 chunk; use 5-10 for channels that may emit short supplier notices.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <div className='rounded-lg border p-4'>
            <div className='mb-4 space-y-1'>
              <h3 className='text-base font-medium'>
                {t('Sensitive matching rules')}
              </h3>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Tune how keywords are matched. Keep fuzzy matching conservative to avoid blocking normal content.'
                )}
              </p>
            </div>

            <div className='grid gap-4 md:grid-cols-2'>
              {[
                {
                  name: 'SensitiveIgnoreCase' as const,
                  label: 'Ignore case',
                  description: 'Match uppercase and lowercase letters as the same.',
                },
                {
                  name: 'SensitiveIgnoreWhitespace' as const,
                  label: 'Ignore spaces',
                  description: 'Match text even when spaces or line breaks are inserted.',
                },
                {
                  name: 'SensitiveIgnorePunctuation' as const,
                  label: 'Ignore punctuation',
                  description: 'Match text even when punctuation or symbols are inserted.',
                },
                {
                  name: 'SensitiveNormalizeWidth' as const,
                  label: 'Normalize full-width characters',
                  description: 'Treat full-width and half-width letters, numbers, and symbols as the same.',
                },
                {
                  name: 'SensitiveRemoveZeroWidth' as const,
                  label: 'Remove zero-width characters',
                  description: 'Remove hidden zero-width and control characters before matching.',
                },
                {
                  name: 'SensitiveCollapseRepeatedChars' as const,
                  label: 'Collapse repeated characters',
                  description: 'Compress repeated characters to catch split or stuttered bypass text.',
                },
                {
                  name: 'SensitiveNormalizeLeet' as const,
                  label: 'Normalize leetspeak',
                  description: 'Treat common substitutions like 0/o, 4/a, @/a, $/s as equivalent.',
                },
                {
                  name: 'SensitiveRegexEnabled' as const,
                  label: 'Enable regex rules',
                  description: 'Apply custom regular-expression rules in addition to keyword matching.',
                },
              ].map((item) => (
                <FormField
                  key={item.name}
                  control={form.control}
                  name={item.name}
                  render={({ field }) => (
                    <FormItem className='flex flex-row items-center justify-between rounded-lg border p-4'>
                      <div className='space-y-0.5'>
                        <FormLabel className='text-base'>
                          {t(item.label)}
                        </FormLabel>
                        <FormDescription>
                          {t(item.description)}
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
              ))}
            </div>

            <div className='mt-4 grid gap-4 md:grid-cols-3'>
              <FormField
                control={form.control}
                name='SensitiveSimilarityThreshold'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Similarity threshold')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        max={100}
                        value={field.value}
                        onChange={(event) =>
                          field.onChange(Number(event.target.value))
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t('100 means exact normalized match only; 80 enables fuzzy matching at 80% similarity.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='SensitiveSimilarityMinLength'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Minimum fuzzy keyword length')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={1}
                        max={50}
                        value={field.value}
                        onChange={(event) =>
                          field.onChange(Number(event.target.value))
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t('Keywords shorter than this length will not use fuzzy matching.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='SensitiveMaxRepeatedChars'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Max repeated characters')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={1}
                        max={10}
                        value={field.value}
                        onChange={(event) =>
                          field.onChange(Number(event.target.value))
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t('When repeated-character collapse is enabled, keep at most this many repeated characters.')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </div>
          </div>

          <FormField
            control={form.control}
            name='SensitiveWords'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Blocked keywords')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={12}
                    placeholder={t('Enter one keyword per line')}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Each line represents one keyword. Leave blank to disable the list but keep the switch states.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='SensitiveRegexPatterns'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Regex rules')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={6}
                    placeholder={t('Enter one regex per line')}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Advanced rules for formats such as group numbers or repeated notices. Invalid regex lines are ignored.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UpstreamMarketingDomains'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Upstream ad domains')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={6}
                    placeholder={t('Enter one domain or URL per line')}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Domains listed here are treated as upstream supplier advertising in error bodies and inspected model outputs. Add root domains such as j3gb.com to cover subdomains.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UpstreamMarketingKeywords'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Upstream marketing keywords')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={8}
                    placeholder={t('Enter one keyword per line')}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Keywords that identify upstream supplier advertising or polluted content. Matches are classified as 503/service unavailable, not 429/rate limited. Add group names, channel IDs, or promotional phrases.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='UpstreamTransientKeywords'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Upstream transient keywords')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={8}
                    placeholder={t('Enter one keyword per line')}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Keywords that indicate a transient upstream issue (rate limiting, cooldown, temporary unavailability). Matches in suspicious Chinese errors are classified as 429/rate limited. Use sparingly to avoid misclassifying normal content.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <div className='rounded-lg border p-4'>
            <div className='mb-4 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
              <div className='space-y-1'>
                <div className='flex items-center gap-2'>
                  <h3 className='text-base font-medium'>
                    {t('Quick channel output inspection')}
                  </h3>
                  <Badge variant='secondary'>
                    {t('{{count}} enabled', { count: enabledChannels.length })}
                  </Badge>
                </div>
                <p className='text-muted-foreground text-sm'>
                  {t(
                    'Select enabled channels that should scan model output for sensitive keywords. The per-channel switch remains available in channel settings.'
                  )}
                </p>
              </div>
              <div className='flex flex-wrap gap-2'>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={
                    enabledChannelsQuery.isLoading || enabledChannels.length === 0
                  }
                  onClick={() => toggleAllChannels(true)}
                >
                  {t('Select all enabled')}
                </Button>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={
                    enabledChannelsQuery.isLoading || enabledChannels.length === 0
                  }
                  onClick={() => toggleAllChannels(false)}
                >
                  {t('Clear selection')}
                </Button>
              </div>
            </div>

            <div className='mb-3 flex items-center gap-3 rounded-md border px-3 py-2'>
              <Checkbox
                checked={allEnabledChannelsSelected}
                indeterminate={someEnabledChannelsSelected}
                onCheckedChange={(value) => toggleAllChannels(!!value)}
                aria-label={t('Select all enabled channels')}
              />
              <div className='min-w-0 flex-1'>
                <p className='text-sm font-medium'>
                  {t('Enable output inspection for selected channels')}
                </p>
                <p className='text-muted-foreground text-xs'>
                  {t('{{selected}} of {{total}} selected', {
                    selected: selectedCount,
                    total: enabledChannels.length,
                  })}
                </p>
              </div>
            </div>

            <ScrollArea className='h-72 rounded-md border'>
              <div className='divide-y'>
                {enabledChannelsQuery.isLoading && (
                  <div className='text-muted-foreground p-4 text-sm'>
                    {t('Loading channels...')}
                  </div>
                )}

                {!enabledChannelsQuery.isLoading &&
                  enabledChannels.length === 0 && (
                    <div className='text-muted-foreground p-4 text-sm'>
                      {t('No enabled channels found')}
                    </div>
                  )}

                {enabledChannels.map((channel) => (
                  <label
                    key={channel.id}
                    className='hover:bg-muted/50 flex cursor-pointer items-center gap-3 p-3'
                  >
                    <Checkbox
                      checked={selectedChannelIds.has(channel.id)}
                      onCheckedChange={(value) =>
                        toggleChannel(channel.id, !!value)
                      }
                      aria-label={t('Select channel {{name}}', {
                        name: channel.name,
                      })}
                    />
                    <div className='min-w-0 flex-1'>
                      <div className='flex flex-wrap items-center gap-2'>
                        <span className='truncate text-sm font-medium'>
                          {channel.name}
                        </span>
                        <Badge variant='outline'>ID {channel.id}</Badge>
                        <Badge variant='secondary'>
                          {t(getChannelTypeLabel(channel.type))}
                        </Badge>
                        {channel.status === CHANNEL_STATUS.ENABLED && (
                          <Badge variant='default'>{t('Enabled')}</Badge>
                        )}
                      </div>
                      <p className='text-muted-foreground mt-1 truncate text-xs'>
                        {channel.models || '-'}
                      </p>
                    </div>
                  </label>
                ))}
              </div>
            </ScrollArea>

            <div className='mt-4 flex flex-wrap items-center gap-2'>
              <Button
                type='button'
                disabled={
                  updateChannelSelection.isPending ||
                  enabledChannelsQuery.isLoading
                }
                onClick={() => updateChannelSelection.mutate()}
              >
                {updateChannelSelection.isPending
                  ? t('Saving...')
                  : t('Save channel output inspection')}
              </Button>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'This only updates currently enabled channels shown above; disabled channels are not changed.'
                )}
              </p>
            </div>
          </div>

          <div className='flex flex-wrap gap-2'>
            <Button type='submit' disabled={updateOption.isPending}>
              {updateOption.isPending
                ? t('Saving...')
                : t('Save sensitive words')}
            </Button>
          </div>
        </form>
      </Form>
    </SettingsSection>
  )
}
