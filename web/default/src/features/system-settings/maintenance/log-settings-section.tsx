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
import { useEffect, useId, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import * as z from 'zod'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { ExternalLink } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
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
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import { MultiSelect } from '@/components/multi-select'
import { getChannels } from '@/features/channels/api'
import {
  getChatLogConfig,
  updateChatLogConfig,
} from '@/features/usage-logs/chat-logs'
import {
  SettingsControlGroup,
  SettingsForm,
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import { safeNumberFieldProps } from '../utils/numeric-field'
import { HistoryLogCleanup } from './history-log-cleanup'

const logSettingsSchema = z.object({
  LogConsumeEnabled: z.boolean(),
  LogConsumeGroups: z.string(),
  ChatLogGroups: z.string(),
  log_setting: z.object({
    user_export_enabled: z.boolean(),
    max_range_days: z.number().int().min(1),
  }),
})

type LogSettingsFormValues = z.infer<typeof logSettingsSchema>

type LogSettingsSectionProps = {
  defaultValues: {
    LogConsumeEnabled: boolean
    LogConsumeGroups: string
    ChatLogGroups: string
    UserUsableGroups: string
    'log_setting.user_export_enabled': boolean
    'log_setting.max_range_days': number
  }
}

const LOG_DISABLED_SENTINEL = '__none__'

function parseStringArray(value: string) {
  try {
    const parsed = JSON.parse(value)
    if (!Array.isArray(parsed)) return []
    return normalizeGroupList(parsed.filter((item) => typeof item === 'string'))
  } catch {
    return []
  }
}

function parseGroupNames(value: string) {
  const groups = new Set<string>(['default'])
  try {
    const parsed = JSON.parse(value)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      Object.keys(parsed).forEach((group) => groups.add(group))
    }
  } catch {
    /* Ignore malformed group config and fall back to current log groups. */
  }
  return normalizeGroupList([...groups])
}

function normalizeGroupList(groups: string[]) {
  return [...new Set(groups.map((group) => group.trim()).filter(Boolean))].sort(
    (a, b) => a.localeCompare(b)
  )
}

function stringifyGroups(groups: string[]) {
  return JSON.stringify(normalizeGroupList(groups))
}

function updateGroupSelection(
  currentValue: string,
  group: string,
  enabled: boolean
) {
  const groups = new Set(parseStringArray(currentValue))
  if (enabled) {
    groups.delete(LOG_DISABLED_SENTINEL)
    groups.add(group)
  } else {
    groups.delete(group)
  }
  return stringifyGroups([...groups])
}

function normalizeChannelIds(ids: number[]) {
  return [
    ...new Set(
      ids.filter((id) => Number.isFinite(id) && id > 0).map((id) => Math.floor(id))
    ),
  ].sort((a, b) => a - b)
}

function groupsForChatLogConfig(value: string) {
  // Preserve the "__none__" sentinel so "disable all groups" survives config saves.
  return parseStringArray(value)
}

export function LogSettingsSection(props: LogSettingsSectionProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()
  const recordingTitleId = useId()
  const searchTitleId = useId()
  const formDefaults = useMemo<LogSettingsFormValues>(
    () => ({
      LogConsumeEnabled: props.defaultValues.LogConsumeEnabled,
      LogConsumeGroups: props.defaultValues.LogConsumeGroups,
      ChatLogGroups: props.defaultValues.ChatLogGroups,
      log_setting: {
        user_export_enabled:
          props.defaultValues['log_setting.user_export_enabled'],
        max_range_days: props.defaultValues['log_setting.max_range_days'],
      },
    }),
    [props.defaultValues]
  )
  const form = useForm<LogSettingsFormValues>({
    resolver: zodResolver(logSettingsSchema),
    defaultValues: formDefaults,
  })

  const [newGroupName, setNewGroupName] = useState('')
  const [chatChannels, setChatChannels] = useState<number[]>([])
  const [defaultChatChannels, setDefaultChatChannels] = useState<number[]>([])
  const [isSavingChatConfig, setIsSavingChatConfig] = useState(false)

  const chatLogConfigQuery = useQuery({
    queryKey: ['chat-log-config'],
    queryFn: getChatLogConfig,
  })

  const channelsQuery = useQuery({
    queryKey: ['chat-log-channel-options'],
    queryFn: () => getChannels({ p: 1, page_size: 200 }),
  })

  useEffect(() => {
    form.reset(formDefaults)
  }, [formDefaults, form])

  useEffect(() => {
    if (!chatLogConfigQuery.data?.success) return
    const channels = normalizeChannelIds(chatLogConfigQuery.data.channels ?? [])
    setChatChannels(channels)
    setDefaultChatChannels(channels)
  }, [chatLogConfigQuery.data])

  const consumeGroupsValue = form.watch('LogConsumeGroups')
  const chatGroupsValue = form.watch('ChatLogGroups')
  const consumeGroups = useMemo(
    () => parseStringArray(consumeGroupsValue),
    [consumeGroupsValue]
  )
  const chatGroups = useMemo(() => parseStringArray(chatGroupsValue), [
    chatGroupsValue,
  ])
  const groupOptions = useMemo(
    () =>
      normalizeGroupList([
        ...parseGroupNames(props.defaultValues.UserUsableGroups),
        ...consumeGroups.filter((group) => group !== LOG_DISABLED_SENTINEL),
        ...chatGroups.filter((group) => group !== LOG_DISABLED_SENTINEL),
      ]),
    [chatGroups, consumeGroups, props.defaultValues.UserUsableGroups]
  )
  const consumeAll = consumeGroups.length === 0
  const chatAll = chatGroups.length === 0
  const chatChannelsAll = chatChannels.length === 0
  const chatLogEnabled = chatLogConfigQuery.data?.enabled === true
  const channelOptions = useMemo(() => {
    const items = channelsQuery.data?.data?.items ?? []
    const fromApi = items.map((channel) => ({
      value: String(channel.id),
      label: channel.name
        ? `#${channel.id} ${channel.name}`
        : `#${channel.id}`,
    }))
    const known = new Set(fromApi.map((item) => item.value))
    const extras = chatChannels
      .filter((id) => !known.has(String(id)))
      .map((id) => ({ value: String(id), label: `#${id}` }))
    return [...fromApi, ...extras]
  }, [channelsQuery.data?.data?.items, chatChannels])

  const setGroupValue = (
    field: 'LogConsumeGroups' | 'ChatLogGroups',
    value: string
  ) => {
    form.setValue(field, value, {
      shouldDirty: true,
      shouldValidate: true,
    })
  }

  const addManualGroup = () => {
    const group = newGroupName.trim()
    if (!group) return
    setGroupValue(
      'ChatLogGroups',
      updateGroupSelection(form.getValues('ChatLogGroups'), group, true)
    )
    setNewGroupName('')
  }

  const closeAllGroups = (field: 'LogConsumeGroups' | 'ChatLogGroups') => {
    setGroupValue(field, stringifyGroups([LOG_DISABLED_SENTINEL]))
  }

  const onSubmit = async (values: LogSettingsFormValues) => {
    const channelsChanged =
      JSON.stringify(chatChannels) !== JSON.stringify(defaultChatChannels)
    const chatGroupsChanged = values.ChatLogGroups !== formDefaults.ChatLogGroups
    const updates = [
      {
        key: 'LogConsumeEnabled',
        value: values.LogConsumeEnabled,
        changed: values.LogConsumeEnabled !== formDefaults.LogConsumeEnabled,
      },
      {
        key: 'LogConsumeGroups',
        value: values.LogConsumeGroups,
        changed: values.LogConsumeGroups !== formDefaults.LogConsumeGroups,
      },
      {
        key: 'log_setting.user_export_enabled',
        value: values.log_setting.user_export_enabled,
        changed:
          values.log_setting.user_export_enabled !==
          formDefaults.log_setting.user_export_enabled,
      },
      {
        key: 'log_setting.max_range_days',
        value: values.log_setting.max_range_days,
        changed:
          values.log_setting.max_range_days !==
          formDefaults.log_setting.max_range_days,
      },
    ]

    if (
      !updates.some((update) => update.changed) &&
      !channelsChanged &&
      !chatGroupsChanged
    ) {
      toast.info(t('No changes to save'))
      return
    }

    for (const update of updates) {
      if (!update.changed) continue
      await updateOption.mutateAsync({
        key: update.key,
        value: update.value,
      })
    }

    // Chat log channels + groups go through dedicated config API so both
    // filters stay in sync (POST replaces both fields together).
    if (channelsChanged || chatGroupsChanged) {
      setIsSavingChatConfig(true)
      try {
        const res = await updateChatLogConfig({
          channels: chatChannels,
          groups: groupsForChatLogConfig(values.ChatLogGroups),
        })
        if (!res.success) {
          throw new Error(res.message || t('Failed to update chat log config'))
        }
        setDefaultChatChannels(chatChannels)
        await queryClient.invalidateQueries({ queryKey: ['chat-log-config'] })
        await queryClient.invalidateQueries({ queryKey: ['system-options'] })
        toast.success(t('Chat log config updated'))
      } catch (error) {
        const message =
          error instanceof Error
            ? error.message
            : t('Failed to update chat log config')
        toast.error(message)
      } finally {
        setIsSavingChatConfig(false)
      }
    }
  }

  return (
    <SettingsSection title={t('Log settings')} className='gap-6'>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending || isSavingChatConfig}
            saveLabel={t('Save log settings')}
          />

          <div
            role='group'
            aria-labelledby={recordingTitleId}
            className='flex min-w-0 flex-col gap-4'
          >
            <h4 id={recordingTitleId} className='font-medium'>
              {t('Log recording')}
            </h4>
            <FormField
              control={form.control}
              name='LogConsumeEnabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Consumption log master switch')}</FormLabel>
                    <FormDescription>
                      {t('When enabled, consumption logs can be written by group.')}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                  <FormMessage />
                </SettingsSwitchItem>
              )}
            />

            <SettingsControlGroup className='space-y-4'>
              <div className='flex flex-wrap items-start justify-between gap-3'>
                <div>
                  <h4 className='text-sm font-medium'>{t('Chat log groups')}</h4>
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'Choose which groups write chat logs. Users cannot see this.'
                    )}
                  </p>
                </div>
                <div className='flex flex-wrap items-center gap-2'>
                  <Badge variant={chatLogEnabled ? 'default' : 'secondary'}>
                    {chatLogEnabled
                      ? t('Chat log recording enabled')
                      : t('Chat log recording disabled')}
                  </Badge>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    render={
                      <Link
                        to='/usage-logs/$section'
                        params={{ section: 'chat' }}
                      />
                    }
                  >
                    {t('View chat logs')}
                    <ExternalLink className='size-3.5' />
                  </Button>
                </div>
              </div>

              <div className='flex flex-wrap gap-2'>
                <Button
                  type='button'
                  variant={chatAll ? 'default' : 'outline'}
                  size='sm'
                  onClick={() => setGroupValue('ChatLogGroups', '[]')}
                >
                  {t('Enable all chat logs')}
                </Button>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={() => closeAllGroups('ChatLogGroups')}
                >
                  {t('Disable all chat logs')}
                </Button>
                <Button
                  type='button'
                  variant={consumeAll ? 'default' : 'outline'}
                  size='sm'
                  onClick={() => setGroupValue('LogConsumeGroups', '[]')}
                >
                  {t('Enable all consumption logs')}
                </Button>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={() => closeAllGroups('LogConsumeGroups')}
                >
                  {t('Disable all consumption logs')}
                </Button>
              </div>

              <div className='rounded-lg border'>
                <div className='text-muted-foreground grid grid-cols-[1fr_auto_auto] gap-3 border-b px-3 py-2 text-xs font-medium'>
                  <span>{t('Group')}</span>
                  <span>{t('Chat logs')}</span>
                  <span>{t('Consumption logs')}</span>
                </div>
                {groupOptions.map((group) => {
                  const chatEnabled = chatAll || chatGroups.includes(group)
                  const consumeEnabled =
                    consumeAll || consumeGroups.includes(group)
                  return (
                    <div
                      key={group}
                      className='grid grid-cols-[1fr_auto_auto] items-center gap-3 border-b px-3 py-3 last:border-b-0'
                    >
                      <div>
                        <div className='font-mono text-sm font-medium'>
                          {group}
                        </div>
                        <div className='text-muted-foreground text-xs'>
                          {chatEnabled
                            ? t('Chat logs on')
                            : t('Chat logs off')}
                          {' / '}
                          {consumeEnabled
                            ? t('Consumption logs on')
                            : t('Consumption logs off')}
                        </div>
                      </div>
                      <Switch
                        checked={chatEnabled}
                        onCheckedChange={(checked) => {
                          const current = form.getValues('ChatLogGroups')
                          const next = chatAll
                            ? checked
                              ? '[]'
                              : stringifyGroups(
                                  groupOptions.filter((item) => item !== group)
                                )
                            : updateGroupSelection(current, group, checked)
                          setGroupValue('ChatLogGroups', next)
                        }}
                        aria-label={t('{{group}} chat logs', { group })}
                      />
                      <Switch
                        checked={consumeEnabled}
                        onCheckedChange={(checked) => {
                          const current = form.getValues('LogConsumeGroups')
                          const next = consumeAll
                            ? checked
                              ? '[]'
                              : stringifyGroups(
                                  groupOptions.filter((item) => item !== group)
                                )
                            : updateGroupSelection(current, group, checked)
                          setGroupValue('LogConsumeGroups', next)
                        }}
                        aria-label={t('{{group}} consumption logs', { group })}
                      />
                    </div>
                  )
                })}
                {groupOptions.length === 0 && (
                  <div className='text-muted-foreground px-3 py-4 text-sm'>
                    {t('No groups yet. Add one manually.')}
                  </div>
                )}
              </div>

              <div className='flex flex-col gap-2 sm:flex-row'>
                <Input
                  value={newGroupName}
                  onChange={(event) => setNewGroupName(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') {
                      event.preventDefault()
                      addManualGroup()
                    }
                  }}
                  placeholder={t('Enter group name')}
                />
                <Button type='button' variant='outline' onClick={addManualGroup}>
                  {t('Add and enable chat logs')}
                </Button>
              </div>

              <div className='space-y-2'>
                <div>
                  <h4 className='text-sm font-medium'>
                    {t('Chat log channels')}
                  </h4>
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'Choose which channels write chat logs. Empty selection records all channels when chat logging is enabled.'
                    )}
                  </p>
                </div>
                <div className='flex flex-wrap gap-2'>
                  <Button
                    type='button'
                    variant={chatChannelsAll ? 'default' : 'outline'}
                    size='sm'
                    onClick={() => setChatChannels([])}
                  >
                    {t('Enable all chat log channels')}
                  </Button>
                </div>
                <MultiSelect
                  options={channelOptions}
                  selected={chatChannels.map(String)}
                  onChange={(values) =>
                    setChatChannels(
                      normalizeChannelIds(
                        values.map((value) => Number.parseInt(value, 10))
                      )
                    )
                  }
                  placeholder={t('Select channels for chat logs')}
                  emptyText={t('No matching channels')}
                  allowCreate
                  createLabel={t('Add channel ID "{{value}}"')}
                />
                <p className='text-muted-foreground text-xs'>
                  {chatChannelsAll
                    ? t(
                        'All channels are included by channel filter (empty list).'
                      )
                    : t('{{count}} channel(s) selected for chat logs', {
                        count: chatChannels.length,
                      })}
                </p>
              </div>

              <p className='text-muted-foreground text-xs'>
                {t(
                  'When no groups are selected, all groups are enabled by default; after disabling all, the corresponding logs are not written.'
                )}
              </p>
            </SettingsControlGroup>
          </div>

          <Separator />

          <div
            role='group'
            aria-labelledby={searchTitleId}
            className='flex min-w-0 flex-col gap-4'
          >
            <h4 id={searchTitleId} className='font-medium'>
              {t('Log search and export')}
            </h4>
            <SettingsFormGrid>
              <FormField
                control={form.control}
                name='log_setting.user_export_enabled'
                render={({ field }) => (
                  <SettingsSwitchItem>
                    <SettingsSwitchContent>
                      <FormLabel>{t('Allow users to export logs')}</FormLabel>
                      <FormDescription>
                        {t(
                          'Users can download their own logs from the usage log page. Administrators can always export.'
                        )}
                      </FormDescription>
                    </SettingsSwitchContent>
                    <FormControl>
                      <Switch
                        checked={field.value}
                        onCheckedChange={field.onChange}
                      />
                    </FormControl>
                    <FormMessage />
                  </SettingsSwitchItem>
                )}
              />
              <FormField
                control={form.control}
                name='log_setting.max_range_days'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Longest log time range (days)')}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={1}
                        step={1}
                        {...safeNumberFieldProps(field)}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'The longest time range a user can view at once in the logs and on the dashboard, and the longest range any export can cover.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </SettingsFormGrid>
          </div>
        </SettingsForm>
      </Form>

      <Separator />

      <HistoryLogCleanup />
    </SettingsSection>
  )
}
