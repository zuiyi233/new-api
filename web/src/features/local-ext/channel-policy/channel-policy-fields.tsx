import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, Plus, Settings2, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import {
  filterSelectableEgressNodes,
  getEgressNodes,
} from '@/features/local-ext/settings/egress/api'
import { TimezoneSelect } from '@/features/local-ext/settings/lib/timezone-select'
import { cn } from '@/lib/utils'

import {
  getChannelPolicy,
  updateChannelPolicy,
  type ChannelPolicyPayload,
  type ChannelScheduleWindow,
} from './api'

const WEEKDAYS = [
  { value: 1, label: 'Mon' },
  { value: 2, label: 'Tue' },
  { value: 3, label: 'Wed' },
  { value: 4, label: 'Thu' },
  { value: 5, label: 'Fri' },
  { value: 6, label: 'Sat' },
  { value: 0, label: 'Sun' },
]

const EGRESS_MODES = ['default', 'fixed', 'pool'] as const
const POOL_STRATEGIES = [
  'weighted_random',
  'failover',
  'health_weighted',
  'sticky_conversation',
] as const

function normalizePolicy(
  channelId: number,
  policy?: Partial<ChannelPolicyPayload> | null
): ChannelPolicyPayload {
  const schedule = policy?.schedule
  const mode = policy?.egress_mode
  return {
    channel_id: channelId,
    schedule: {
      enabled: schedule?.enabled ?? false,
      timezone: schedule?.timezone || 'Asia/Shanghai',
      windows: Array.isArray(schedule?.windows) ? schedule.windows : [],
    },
    peak_skip_models: Array.isArray(policy?.peak_skip_models)
      ? policy.peak_skip_models
      : [],
    cooldown_seconds:
      typeof policy?.cooldown_seconds === 'number'
        ? policy.cooldown_seconds
        : null,
    disable_auto_ban_on_429: policy?.disable_auto_ban_on_429 ?? false,
    egress_mode: mode === 'fixed' || mode === 'pool' ? mode : 'default',
    egress_ids: Array.isArray(policy?.egress_ids) ? policy.egress_ids : [],
    egress_strategy: policy?.egress_strategy || 'weighted_random',
    egress_sticky_key: policy?.egress_sticky_key || '',
    egress_failover_enabled: policy?.egress_failover_enabled ?? false,
    egress_required: policy?.egress_required ?? false,
    max_concurrency: policy?.max_concurrency ?? 0,
    concurrency_queue_wait_ms: policy?.concurrency_queue_wait_ms ?? 0,
    completion_sensitive_check_enabled:
      policy?.completion_sensitive_check_enabled ?? false,
    multi_key_egress_id: policy?.multi_key_egress_id || '',
    multi_key_switch_cooldown_seconds:
      policy?.multi_key_switch_cooldown_seconds ?? 0,
    multi_key_per_key_limit_per_minute:
      policy?.multi_key_per_key_limit_per_minute ?? 0,
    updated_at: policy?.updated_at ?? 0,
  }
}

function policyConfigured(policy: ChannelPolicyPayload): boolean {
  return (
    policy.cooldown_seconds !== null ||
    policy.disable_auto_ban_on_429 ||
    policy.schedule.enabled ||
    policy.schedule.windows.length > 0 ||
    policy.peak_skip_models.length > 0 ||
    policy.egress_mode !== 'default' ||
    policy.max_concurrency > 0 ||
    policy.concurrency_queue_wait_ms > 0 ||
    policy.completion_sensitive_check_enabled ||
    Boolean(policy.multi_key_egress_id) ||
    policy.multi_key_switch_cooldown_seconds > 0 ||
    policy.multi_key_per_key_limit_per_minute > 0
  )
}

function egressModeLabelKey(mode: ChannelPolicyPayload['egress_mode']): string {
  if (mode === 'fixed') return 'Fixed egress node'
  if (mode === 'pool') return 'Egress pool'
  return 'Do not specify egress'
}

function egressStrategyLabelKey(strategy: string): string {
  switch (strategy) {
    case 'fixed':
      return 'Fixed egress node'
    case 'failover':
      return 'Automatic failover'
    case 'health_weighted':
      return 'Health weighted'
    case 'sticky_conversation':
      return 'Sticky by conversation'
    default:
      return 'Weighted distribution'
  }
}

function windowKey(window: ChannelScheduleWindow): string {
  return `${window.days.join('-')}|${window.start}|${window.end}`
}

type ChannelPolicyFieldsProps = {
  channelId: number
  models?: string
}

export function LocalChannelPolicyFields(props: ChannelPolicyFieldsProps) {
  return <ChannelPolicyEditor key={props.channelId} {...props} />
}

function ChannelPolicyEditor(props: ChannelPolicyFieldsProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const queryKey = ['ext-channel-policy', props.channelId] as const
  const [openOverride, setOpenOverride] = useState<boolean | null>(null)
  const [draftState, setDraftState] = useState<ChannelPolicyPayload | null>(
    null
  )

  const policyQuery = useQuery({
    queryKey,
    queryFn: () => getChannelPolicy(props.channelId),
    enabled: props.channelId > 0,
  })

  const egressQuery = useQuery({
    queryKey: ['egress-nodes', 'channel-policy'],
    queryFn: async () => (await getEgressNodes()).data ?? [],
    staleTime: 60_000,
  })

  const queriedPolicy = useMemo(
    () => normalizePolicy(props.channelId, policyQuery.data),
    [policyQuery.data, props.channelId]
  )
  const draft = draftState ?? queriedPolicy
  const open = openOverride ?? policyConfigured(draft)

  const saveMutation = useMutation({
    mutationFn: () => updateChannelPolicy(props.channelId, draft),
    onSuccess: (saved) => {
      const normalized = normalizePolicy(props.channelId, saved)
      setDraftState(normalized)
      queryClient.setQueryData(queryKey, normalized)
      toast.success(t('Channel policy saved'))
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to save channel policy'))
    },
  })

  const modelNames = useMemo(() => {
    const names = new Set<string>()
    for (const name of (props.models ?? '').split(',')) {
      const trimmed = name.trim()
      if (trimmed) names.add(trimmed)
    }
    for (const name of draft.peak_skip_models) {
      if (name) names.add(name)
    }
    return [...names]
  }, [props.models, draft.peak_skip_models])

  const selectableNodes = useMemo(
    () => filterSelectableEgressNodes(egressQuery.data ?? []),
    [egressQuery.data]
  )

  const update = <K extends keyof ChannelPolicyPayload>(
    key: K,
    value: ChannelPolicyPayload[K]
  ) => {
    setDraftState((current) => ({
      ...(current ?? queriedPolicy),
      [key]: value,
    }))
  }

  const updateSchedule = <K extends keyof ChannelPolicyPayload['schedule']>(
    key: K,
    value: ChannelPolicyPayload['schedule'][K]
  ) => {
    setDraftState((current) => {
      const base = current ?? queriedPolicy
      return { ...base, schedule: { ...base.schedule, [key]: value } }
    })
  }

  const updateWindow = (
    index: number,
    patch: Partial<ChannelScheduleWindow>
  ) => {
    setDraftState((current) => {
      const base = current ?? queriedPolicy
      return {
        ...base,
        schedule: {
          ...base.schedule,
          windows: base.schedule.windows.map((window, windowIndex) =>
            windowIndex === index ? { ...window, ...patch } : window
          ),
        },
      }
    })
  }

  const toggleDay = (windowIndex: number, day: number) => {
    const window = draft.schedule.windows[windowIndex]
    if (!window) return
    const days = window.days.includes(day)
      ? window.days.filter((value) => value !== day)
      : [...window.days, day]
    updateWindow(windowIndex, { days })
  }

  const togglePeakSkip = (model: string) => {
    update(
      'peak_skip_models',
      draft.peak_skip_models.includes(model)
        ? draft.peak_skip_models.filter((name) => name !== model)
        : [...draft.peak_skip_models, model]
    )
  }

  const handleModeChange = (value: string | null) => {
    if (!value) return
    const mode = value === 'fixed' || value === 'pool' ? value : 'default'
    setDraftState((current) => {
      const base = current ?? queriedPolicy
      let ids = base.egress_ids
      if (mode === 'default') ids = []
      if (mode === 'fixed') ids = ids.slice(0, 1)
      if (mode === 'pool') ids = [...new Set(ids)]
      return {
        ...base,
        egress_mode: mode,
        egress_ids: ids,
        egress_strategy: mode === 'pool' ? base.egress_strategy : 'fixed',
        egress_required: mode === 'default' ? false : base.egress_required,
      }
    })
  }

  const toggleEgressId = (id: string) => {
    setDraftState((current) => {
      const base = current ?? queriedPolicy
      if (base.egress_mode === 'fixed') {
        return {
          ...base,
          egress_ids: base.egress_ids.includes(id) ? [] : [id],
        }
      }
      const exists = base.egress_ids.includes(id)
      return {
        ...base,
        egress_ids: exists
          ? base.egress_ids.filter((value) => value !== id)
          : [...base.egress_ids, id],
      }
    })
  }

  const handleSave = async () => {
    if (draft.egress_mode === 'fixed' && draft.egress_ids.length !== 1) {
      toast.error(t('Please select a fixed egress node'))
      return
    }
    if (draft.egress_mode === 'pool' && draft.egress_ids.length < 2) {
      toast.error(t('Please select at least two egress nodes'))
      return
    }
    await saveMutation.mutateAsync()
  }

  const summaryParts: string[] = []
  if (draft.egress_mode !== 'default') {
    summaryParts.push(
      t('Egress: {{mode}}', {
        mode: t(egressModeLabelKey(draft.egress_mode)),
      })
    )
  }
  if (draft.peak_skip_models.length > 0) {
    summaryParts.push(
      t('{{count}} models skipped at peak', {
        count: draft.peak_skip_models.length,
      })
    )
  }
  if (draft.schedule.enabled) {
    summaryParts.push(
      t('{{count}} schedule windows', {
        count: draft.schedule.windows.length,
      })
    )
  }
  if (draft.cooldown_seconds !== null) {
    summaryParts.push(
      draft.cooldown_seconds > 0
        ? t('Cooldown {{seconds}}s', { seconds: draft.cooldown_seconds })
        : t('Cooldown disabled')
    )
  }
  if (draft.disable_auto_ban_on_429) {
    summaryParts.push(t('Do not auto-disable on 429'))
  }
  if (draft.max_concurrency > 0) {
    summaryParts.push(t('Concurrency limit: {{limit}}', { limit: draft.max_concurrency }))
  }
  const summary =
    summaryParts.length > 0 ? summaryParts.join(' · ') : t('Nothing configured')

  return (
    <div className='border-border/60 rounded-lg border'>
      <button
        type='button'
        className='hover:bg-muted/40 flex w-full items-center justify-between gap-3 rounded-lg px-3 py-3 text-left transition-colors'
        aria-expanded={open}
        onClick={() => {
          setOpenOverride(!open)
        }}
      >
        <div className='flex min-w-0 items-start gap-3'>
          <span className='bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-md'>
            <Settings2 className='h-4 w-4' aria-hidden='true' />
          </span>
          <div className='flex min-w-0 flex-col gap-0.5'>
            <div className='text-[13px] font-semibold'>
              {t('Channel policy')}
            </div>
            <div className='text-muted-foreground truncate text-xs'>
              {summary}
            </div>
          </div>
        </div>
        <ChevronDown
          className={cn(
            'text-muted-foreground h-4 w-4 shrink-0 transition-transform',
            open && 'rotate-180'
          )}
          aria-hidden='true'
        />
      </button>

      {open && (
        <div className='divide-border border-t'>
          <div className='space-y-4 px-4 py-4'>
            <div className='space-y-1'>
              <h4 className='text-sm font-medium'>
                {t('Routing availability')}
              </h4>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'These settings are stored in the channel policy table and apply to routing and error handling.'
                )}
              </p>
            </div>

            <div className='grid gap-4 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label htmlFor='local-channel-policy-cooldown'>
                  {t('Short cooldown (seconds)')}
                </Label>
                <Input
                  id='local-channel-policy-cooldown'
                  type='number'
                  min={0}
                  max={3600}
                  placeholder={t('Inherit global setting')}
                  value={draft.cooldown_seconds ?? ''}
                  onChange={(event) =>
                    update(
                      'cooldown_seconds',
                      event.target.value === ''
                        ? null
                        : Number(event.target.value)
                    )
                  }
                />
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'After a transient upstream failure this channel stops receiving traffic for the cooldown window. Leave empty to inherit the global value; 0 disables it for this channel.'
                  )}
                </p>
              </div>
              <div className='space-y-2'>
                <Label>{t('Do not auto-disable on 429')}</Label>
                <div className='flex items-center gap-2'>
                  <Switch
                    checked={draft.disable_auto_ban_on_429}
                    onCheckedChange={(checked) =>
                      update('disable_auto_ban_on_429', checked)
                    }
                  />
                  <span className='text-muted-foreground text-xs'>
                    {t(
                      'Treat upstream 429 as recoverable rate limiting for this channel'
                    )}
                  </span>
                </div>
              </div>
            </div>

            <div className='space-y-3 rounded-md border p-3'>
              <div className='flex items-center justify-between gap-3'>
                <div className='space-y-0.5'>
                  <Label>{t('Availability schedule')}</Label>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Outside these windows the channel stays enabled but is skipped when routing'
                    )}
                  </p>
                </div>
                <Switch
                  checked={draft.schedule.enabled}
                  onCheckedChange={(checked) =>
                    updateSchedule('enabled', checked)
                  }
                />
              </div>

              {draft.schedule.enabled && (
                <div className='space-y-3'>
                  <div className='space-y-1'>
                    <Label>{t('Schedule timezone')}</Label>
                    <TimezoneSelect
                      value={draft.schedule.timezone}
                      onChange={(value) => updateSchedule('timezone', value)}
                    />
                  </div>

                  {draft.schedule.windows.length === 0 && (
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'No windows yet. Without a window the channel is always available.'
                      )}
                    </p>
                  )}

                  {draft.schedule.windows.map((window, windowIndex) => (
                    <div
                      key={windowKey(window)}
                      className='space-y-2 rounded-md border p-3'
                    >
                      <div className='flex flex-wrap gap-1'>
                        {WEEKDAYS.map((weekday) => {
                          const selected = (window.days ?? []).includes(
                            weekday.value
                          )
                          return (
                            <Button
                              key={weekday.value}
                              type='button'
                              size='sm'
                              variant={selected ? 'default' : 'outline'}
                              onClick={() =>
                                toggleDay(windowIndex, weekday.value)
                              }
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
                          value={window.start}
                          onChange={(event) =>
                            updateWindow(windowIndex, {
                              start: event.target.value,
                            })
                          }
                        />
                        <span className='text-muted-foreground text-sm'>-</span>
                        <Input
                          type='time'
                          className='w-32'
                          value={window.end}
                          onChange={(event) =>
                            updateWindow(windowIndex, {
                              end: event.target.value,
                            })
                          }
                        />
                        <Button
                          type='button'
                          size='icon'
                          variant='ghost'
                          aria-label={t('Remove window')}
                          onClick={() =>
                            updateSchedule(
                              'windows',
                              draft.schedule.windows.filter(
                                (_, index) => index !== windowIndex
                              )
                            )
                          }
                        >
                          <Trash2 className='h-4 w-4' />
                        </Button>
                      </div>
                    </div>
                  ))}

                  <Button
                    type='button'
                    size='sm'
                    variant='outline'
                    onClick={() =>
                      updateSchedule('windows', [
                        ...draft.schedule.windows,
                        { days: [], start: '09:00', end: '18:00' },
                      ])
                    }
                  >
                    <Plus className='mr-1 h-4 w-4' />
                    {t('Add window')}
                  </Button>
                </div>
              )}
            </div>

            <div className='space-y-2'>
              <Label>{t('Skip during peak')}</Label>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'During the peak window these models stop using this channel and are served by the other channels that list the same model name.'
                )}
              </p>
              {modelNames.length === 0 ? (
                <p className='text-muted-foreground text-xs'>
                  {t('Add models to this channel first.')}
                </p>
              ) : (
                <div className='flex max-h-40 flex-wrap gap-1 overflow-y-auto'>
                  {modelNames.map((model) => (
                    <Button
                      key={model}
                      type='button'
                      size='sm'
                      variant={
                        draft.peak_skip_models.includes(model)
                          ? 'default'
                          : 'outline'
                      }
                      onClick={() => togglePeakSkip(model)}
                    >
                      {model}
                    </Button>
                  ))}
                </div>
              )}
            </div>
          </div>

          <div className='space-y-3 border-t px-4 py-4'>
            <h4 className='text-sm font-medium'>{t('Egress line')}</h4>
            <div className='grid gap-4 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label htmlFor='local-channel-egress-mode'>
                  {t('Egress line')}
                </Label>
                <Select
                  items={[
                    { value: 'default', label: t(egressModeLabelKey('default')) },
                    { value: 'fixed', label: t(egressModeLabelKey('fixed')) },
                    { value: 'pool', label: t(egressModeLabelKey('pool')) },
                  ]}
                  value={draft.egress_mode}
                  onValueChange={handleModeChange}
                >
                  <SelectTrigger id='local-channel-egress-mode' className='w-full'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    <SelectGroup>
                      {EGRESS_MODES.map((mode) => (
                        <SelectItem key={mode} value={mode}>
                          {t(egressModeLabelKey(mode))}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>

              {draft.egress_mode !== 'default' && (
                <div className='space-y-2'>
                  <Label htmlFor='local-channel-egress-strategy'>
                    {t('Egress strategy')}
                  </Label>
                  <Select
                    items={
                      draft.egress_mode === 'fixed'
                        ? [
                            {
                              value: 'fixed',
                              label: t(egressStrategyLabelKey('fixed')),
                            },
                          ]
                        : POOL_STRATEGIES.map((strategy) => ({
                            value: strategy,
                            label: t(egressStrategyLabelKey(strategy)),
                          }))
                    }
                    value={draft.egress_strategy}
                    onValueChange={(value) => {
                      if (value) update('egress_strategy', value)
                    }}
                    disabled={draft.egress_mode === 'fixed'}
                  >
                    <SelectTrigger
                      id='local-channel-egress-strategy'
                      className='w-full'
                    >
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent alignItemWithTrigger={false}>
                      <SelectGroup>
                        {(draft.egress_mode === 'fixed'
                          ? (['fixed'] as const)
                          : POOL_STRATEGIES
                        ).map((strategy) => (
                          <SelectItem key={strategy} value={strategy}>
                            {t(egressStrategyLabelKey(strategy))}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
              )}
            </div>

            {draft.egress_mode !== 'default' && (
              <div className='space-y-2'>
                <Label>{t('Egress nodes')}</Label>
                {selectableNodes.length > 0 ? (
                  <div className='flex max-h-40 flex-wrap gap-1 overflow-y-auto'>
                    {selectableNodes.map((node) => (
                      <Button
                        key={node.id}
                        type='button'
                        size='sm'
                        variant={
                          draft.egress_ids.includes(node.id)
                            ? 'default'
                            : 'outline'
                        }
                        onClick={() => toggleEgressId(node.id)}
                      >
                        {node.name || node.id}
                        {node.region ? ` · ${node.region}` : ''}
                      </Button>
                    ))}
                  </div>
                ) : (
                  <Input
                    placeholder={t('Comma separated egress node IDs')}
                    value={draft.egress_ids.join(',')}
                    onChange={(event) =>
                      update(
                        'egress_ids',
                        event.target.value
                          .split(',')
                          .map((value) => value.trim())
                          .filter(Boolean)
                      )
                    }
                  />
                )}
                {draft.egress_ids.length > 0 && (
                  <div className='flex flex-wrap items-center gap-1'>
                    {draft.egress_ids.map((id) => (
                      <Badge key={id} variant='secondary'>
                        {id}
                      </Badge>
                    ))}
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      onClick={() => update('egress_ids', [])}
                    >
                      {t('Clear')}
                    </Button>
                  </div>
                )}
              </div>
            )}

            {draft.egress_mode !== 'default' && (
              <div className='grid gap-4 sm:grid-cols-2'>
                <div className='space-y-2'>
                  <Label htmlFor='local-channel-egress-sticky'>
                    {t('Egress sticky key')}
                  </Label>
                  <Input
                    id='local-channel-egress-sticky'
                    placeholder={t('Optional')}
                    value={draft.egress_sticky_key}
                    onChange={(event) =>
                      update('egress_sticky_key', event.target.value)
                    }
                  />
                </div>
                <div className='flex items-center justify-between gap-2 rounded-md border px-3 py-2'>
                  <span className='text-sm'>{t('Egress required')}</span>
                  <Switch
                    checked={draft.egress_required}
                    onCheckedChange={(checked) =>
                      update('egress_required', checked)
                    }
                  />
                </div>
                <div className='flex items-center justify-between gap-2 rounded-md border px-3 py-2'>
                  <span className='text-sm'>
                    {t('Egress failover enabled')}
                  </span>
                  <Switch
                    checked={draft.egress_failover_enabled}
                    onCheckedChange={(checked) =>
                      update('egress_failover_enabled', checked)
                    }
                  />
                </div>
              </div>
            )}
          </div>

          <div className='space-y-3 border-t px-4 py-4'>
            <h4 className='text-sm font-medium'>
              {t('Concurrency and completion checks')}
            </h4>
            <div className='grid gap-4 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label htmlFor='local-channel-max-concurrency'>
                  {t('Max concurrency')}
                </Label>
                <Input
                  id='local-channel-max-concurrency'
                  type='number'
                  min={0}
                  value={draft.max_concurrency}
                  onChange={(event) =>
                    update('max_concurrency', Number(event.target.value) || 0)
                  }
                />
                <p className='text-muted-foreground text-xs'>
                  {t('0 means unlimited')}
                </p>
              </div>
              <div className='space-y-2'>
                <Label htmlFor='local-channel-queue-wait'>
                  {t('Channel queue wait')}
                </Label>
                <Input
                  id='local-channel-queue-wait'
                  type='number'
                  min={0}
                  placeholder='30000'
                  value={draft.concurrency_queue_wait_ms}
                  onChange={(event) =>
                    update(
                      'concurrency_queue_wait_ms',
                      Number(event.target.value) || 0
                    )
                  }
                />
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Maximum wait time in milliseconds when all limited channels are busy; 0 uses the default'
                  )}
                </p>
              </div>
            </div>
            <div className='flex items-center justify-between gap-2 rounded-md border px-3 py-2'>
              <div className='space-y-0.5'>
                <span className='text-sm'>
                  {t('Completion sensitive check')}
                </span>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Apply the completion sensitive check for this channel'
                  )}
                </p>
              </div>
              <Switch
                checked={draft.completion_sensitive_check_enabled}
                onCheckedChange={(checked) =>
                  update('completion_sensitive_check_enabled', checked)
                }
              />
            </div>
          </div>

          <div className='space-y-3 border-t px-4 py-4'>
            <h4 className='text-sm font-medium'>{t('Multi-key routing')}</h4>
            <div className='grid gap-4 sm:grid-cols-3'>
              <div className='space-y-2'>
                <Label htmlFor='local-channel-multi-key-egress'>
                  {t('Multi-key egress node ID')}
                </Label>
                <Input
                  id='local-channel-multi-key-egress'
                  value={draft.multi_key_egress_id}
                  onChange={(event) =>
                    update('multi_key_egress_id', event.target.value)
                  }
                />
              </div>
              <div className='space-y-2'>
                <Label htmlFor='local-channel-multi-key-cooldown'>
                  {t('Multi-key switch cooldown (seconds)')}
                </Label>
                <Input
                  id='local-channel-multi-key-cooldown'
                  type='number'
                  min={0}
                  value={draft.multi_key_switch_cooldown_seconds}
                  onChange={(event) =>
                    update(
                      'multi_key_switch_cooldown_seconds',
                      Number(event.target.value) || 0
                    )
                  }
                />
              </div>
              <div className='space-y-2'>
                <Label htmlFor='local-channel-multi-key-limit'>
                  {t('Multi-key per-key limit per minute')}
                </Label>
                <Input
                  id='local-channel-multi-key-limit'
                  type='number'
                  min={0}
                  value={draft.multi_key_per_key_limit_per_minute}
                  onChange={(event) =>
                    update(
                      'multi_key_per_key_limit_per_minute',
                      Number(event.target.value) || 0
                    )
                  }
                />
              </div>
            </div>
          </div>

          <div className='flex justify-end gap-2 border-t px-4 py-3'>
            <Button
              type='button'
              size='sm'
              onClick={() => void handleSave()}
              disabled={saveMutation.isPending || policyQuery.isLoading}
            >
              {saveMutation.isPending
                ? t('Saving...')
                : t('Save channel policy')}
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}
