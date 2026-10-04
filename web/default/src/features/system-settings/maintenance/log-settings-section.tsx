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
import { useEffect, useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import * as z from 'zod'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { ExternalLink } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatTimestampToDate } from '@/lib/format'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { DateTimePicker } from '@/components/datetime-picker'
import { MultiSelect } from '@/components/multi-select'
import { getChannels } from '@/features/channels/api'
import {
  getChatLogConfig,
  updateChatLogConfig,
} from '@/features/usage-logs/chat-logs'
import { deleteLogsBefore } from '../api'
import {
  SettingsControlGroup,
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const logSettingsSchema = z.object({
  LogConsumeEnabled: z.boolean(),
  LogConsumeGroups: z.string(),
  ChatLogGroups: z.string(),
})

type LogSettingsFormValues = z.infer<typeof logSettingsSchema>

type LogSettingsSectionProps = {
  defaultEnabled: boolean
  defaultConsumeGroups: string
  defaultChatGroups: string
  userUsableGroups: string
}

const HOURS_IN_DAY = 24
const LOG_DISABLED_SENTINEL = '__none__'

const getDateHoursAgo = (hours: number) => {
  const date = new Date()
  date.setHours(date.getHours() - hours)
  return date
}

const getDateDaysAgo = (days: number) => getDateHoursAgo(days * HOURS_IN_DAY)

const quickSelectOptions = [
  {
    label: '24 hours ago',
    getValue: () => getDateHoursAgo(24),
  },
  {
    label: '7 days ago',
    getValue: () => getDateDaysAgo(7),
  },
  {
    label: '30 days ago',
    getValue: () => getDateDaysAgo(30),
  },
]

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

export function LogSettingsSection({
  defaultEnabled,
  defaultConsumeGroups,
  defaultChatGroups,
  userUsableGroups,
}: LogSettingsSectionProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()
  const form = useForm<LogSettingsFormValues>({
    resolver: zodResolver(logSettingsSchema),
    defaultValues: {
      LogConsumeEnabled: defaultEnabled,
      LogConsumeGroups: defaultConsumeGroups,
      ChatLogGroups: defaultChatGroups,
    },
  })

  const [purgeDate, setPurgeDate] = useState<Date | undefined>(() =>
    getDateDaysAgo(30)
  )
  const [isCleaning, setIsCleaning] = useState(false)
  const [showConfirmDialog, setShowConfirmDialog] = useState(false)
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
    form.reset({
      LogConsumeEnabled: defaultEnabled,
      LogConsumeGroups: defaultConsumeGroups,
      ChatLogGroups: defaultChatGroups,
    })
  }, [defaultChatGroups, defaultConsumeGroups, defaultEnabled, form])

  useEffect(() => {
    if (!chatLogConfigQuery.data?.success) return
    const channels = normalizeChannelIds(chatLogConfigQuery.data.channels ?? [])
    setChatChannels(channels)
    setDefaultChatChannels(channels)
  }, [chatLogConfigQuery.data])

  const purgeTimestamp = useMemo(() => {
    if (!purgeDate) return null
    return Math.floor(purgeDate.getTime() / 1000)
  }, [purgeDate])

  const formattedPurgeDate = useMemo(() => {
    if (!purgeDate) return ''
    return formatTimestampToDate(purgeDate.getTime(), 'milliseconds')
  }, [purgeDate])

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
        ...parseGroupNames(userUsableGroups),
        ...consumeGroups.filter((group) => group !== LOG_DISABLED_SENTINEL),
        ...chatGroups.filter((group) => group !== LOG_DISABLED_SENTINEL),
      ]),
    [chatGroups, consumeGroups, userUsableGroups]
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
    const chatGroupsChanged = values.ChatLogGroups !== defaultChatGroups
    const updates = [
      {
        key: 'LogConsumeEnabled',
        value: values.LogConsumeEnabled,
        changed: values.LogConsumeEnabled !== defaultEnabled,
      },
      {
        key: 'LogConsumeGroups',
        value: values.LogConsumeGroups,
        changed: values.LogConsumeGroups !== defaultConsumeGroups,
      },
    ]

    if (!updates.some((update) => update.changed) && !channelsChanged && !chatGroupsChanged) {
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

  const handleRequestCleanLogs = () => {
    if (!purgeTimestamp) {
      toast.error(t('Please select a cleanup time first'))
      return
    }

    setShowConfirmDialog(true)
  }

  const handleCleanLogs = async () => {
    if (!purgeTimestamp) {
      toast.error(t('Please select a cleanup time first'))
      return
    }

    setIsCleaning(true)
    try {
      const res = await deleteLogsBefore(purgeTimestamp)
      if (!res.success) {
        throw new Error(res.message || t('Failed to clean logs'))
      }
      const count = res.data ?? 0
      toast.success(
        count > 0
          ? t('Cleaned {{count}} logs', { count })
          : t('No matching logs to clean')
      )
    } catch (error) {
      const message =
        error instanceof Error ? error.message : t('Failed to clean logs')
      toast.error(message)
    } finally {
      setIsCleaning(false)
    }
  }

  return (
    <SettingsSection title={t('Log settings')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending || isSavingChatConfig}
            saveLabel={t('Save log settings')}
          />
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
                    <Link to='/usage-logs/$section' params={{ section: 'chat' }} />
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
                        {chatEnabled ? t('Chat logs on') : t('Chat logs off')}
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
                <h4 className='text-sm font-medium'>{t('Chat log channels')}</h4>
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
                  ? t('All channels are included by channel filter (empty list).')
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

          <SettingsControlGroup className='space-y-3'>
            <div>
              <h4 className='text-sm font-medium'>{t('Clean history logs')}</h4>
              <p className='text-muted-foreground text-sm'>
                {t('Delete logs before the selected time.')}
              </p>
            </div>
            <DateTimePicker value={purgeDate} onChange={setPurgeDate} />
            <div className='flex flex-wrap gap-3'>
              {quickSelectOptions.map((option) => (
                <Button
                  key={option.label}
                  type='button'
                  variant='outline'
                  onClick={() => setPurgeDate(option.getValue())}
                >
                  {t(option.label)}
                </Button>
              ))}
              <Button
                type='button'
                variant='destructive'
                onClick={handleRequestCleanLogs}
                disabled={isCleaning}
              >
                {isCleaning ? t('Cleaning...') : t('Clean logs')}
              </Button>
            </div>
          </SettingsControlGroup>
        </SettingsForm>
      </Form>
      <AlertDialog open={showConfirmDialog} onOpenChange={setShowConfirmDialog}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Confirm log cleanup')}</AlertDialogTitle>
            <AlertDialogDescription>
              {formattedPurgeDate
                ? t('Logs before {{date}} will be permanently deleted.', {
                    date: formattedPurgeDate,
                  })
                : t(
                    'Logs before the selected time will be permanently deleted.'
                  )}{' '}
              {t('This action cannot be undone.')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={isCleaning}>
              {t('Cancel')}
            </AlertDialogCancel>
            <AlertDialogAction onClick={handleCleanLogs} disabled={isCleaning}>
              {isCleaning ? t('Cleaning...') : t('Delete logs')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SettingsSection>
  )
}
