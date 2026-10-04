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
import { Loader2, Route } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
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
import { MultiSelect } from '@/components/multi-select'
import {
  filterSelectableEgressNodes,
  getEgressNodes,
} from '@/features/system-settings/operations/egress/api'
import type { EgressNode } from '@/features/system-settings/operations/egress/types'
import { updateChannel } from '../../api'
import { channelsQueryKeys } from '../../lib'
import type { Channel, ChannelSettings } from '../../types'

type EgressMode = NonNullable<ChannelSettings['egress_mode']>
type EgressStrategy = NonNullable<ChannelSettings['egress_strategy']>
type PoolEgressStrategy = Exclude<EgressStrategy, 'fixed'>

type EgressEditDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  channel: Channel | null
}

const POOL_STRATEGIES: PoolEgressStrategy[] = [
  'weighted_random',
  'failover',
  'health_weighted',
  'sticky_conversation',
]

function parseChannelSettings(setting?: string | null): ChannelSettings {
  if (!setting) return {}
  try {
    const parsed = JSON.parse(setting)
    return parsed && typeof parsed === 'object' ? parsed : {}
  } catch {
    return {}
  }
}

function normalizeEgressIds(mode: EgressMode, ids: string[]): string[] {
  const cleanIds = ids.map((id) => id.trim()).filter(Boolean)
  if (mode === 'fixed') return cleanIds.slice(0, 1)
  if (mode === 'pool') return Array.from(new Set(cleanIds))
  return []
}

function isPoolEgressStrategy(
  strategy: EgressStrategy | undefined
): strategy is PoolEgressStrategy {
  return POOL_STRATEGIES.includes(strategy as PoolEgressStrategy)
}

function strategyLabel(
  strategy: PoolEgressStrategy,
  t: (key: string) => string
) {
  switch (strategy) {
    case 'failover':
      return t('Automatic failover')
    case 'health_weighted':
      return t('Health weighted')
    case 'sticky_conversation':
      return t('Sticky by conversation')
    default:
      return t('Weighted distribution')
  }
}

function formatNodeLabel(node: EgressNode, t: (key: string) => string) {
  return [
    node.name || node.id,
    node.region,
    node.proxy_configured ? t('Proxy egress') : t('Cluster direct'),
    node.detected_public_ip,
  ]
    .filter(Boolean)
    .join(' · ')
}

export function EgressEditDialog({
  open,
  onOpenChange,
  channel,
}: EgressEditDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [mode, setMode] = useState<EgressMode>('default')
  const [egressIds, setEgressIds] = useState<string[]>([])
  const [strategy, setStrategy] = useState<EgressStrategy>('weighted_random')
  const [required, setRequired] = useState(false)
  const [isSaving, setIsSaving] = useState(false)

  const egressNodesQuery = useQuery({
    queryKey: ['egress-nodes', 'channel-egress-edit'],
    queryFn: getEgressNodes,
    enabled: open,
  })

  const selectableNodes = useMemo(() => {
    return filterSelectableEgressNodes(egressNodesQuery.data?.data || [])
  }, [egressNodesQuery.data?.data])

  const nodeOptions = useMemo(() => {
    return selectableNodes.map((node) => ({
      value: node.id,
      label: formatNodeLabel(node, t),
    }))
  }, [selectableNodes, t])

  useEffect(() => {
    if (!open || !channel) return
    const settings = parseChannelSettings(channel.setting)
    const nextMode =
      settings.egress_mode === 'fixed' || settings.egress_mode === 'pool'
        ? settings.egress_mode
        : 'default'
    const nextStrategy = isPoolEgressStrategy(settings.egress_strategy)
      ? settings.egress_strategy
      : 'weighted_random'

    setMode(nextMode)
    setEgressIds(
      normalizeEgressIds(
        nextMode,
        Array.isArray(settings.egress_ids) ? settings.egress_ids : []
      )
    )
    setStrategy(nextStrategy)
    setRequired(settings.egress_required === true)
  }, [channel, open])

  const handleModeChange = (value: EgressMode | null) => {
    if (!value) return
    const nextMode = value as EgressMode
    setMode(nextMode)
    if (nextMode === 'default') {
      setEgressIds([])
      setRequired(false)
      return
    }
    if (nextMode === 'fixed') {
      setEgressIds((ids) => normalizeEgressIds('fixed', ids))
      return
    }
    setStrategy((current) =>
      isPoolEgressStrategy(current) ? current : 'weighted_random'
    )
  }

  const handleStrategyChange = (value: EgressStrategy | null) => {
    if (!value) return
    setStrategy(value)
  }

  const handleSave = async () => {
    if (!channel) return

    const nextIds = normalizeEgressIds(mode, egressIds)
    if (mode === 'fixed' && nextIds.length === 0) {
      toast.error(t('Please select a fixed egress node'))
      return
    }
    if (mode === 'pool' && nextIds.length < 2) {
      toast.error(t('Please select at least two egress nodes'))
      return
    }

    const nextSettings: ChannelSettings = {
      ...parseChannelSettings(channel.setting),
      egress_mode: mode,
      egress_ids: nextIds,
      egress_strategy: mode === 'pool' ? strategy : 'fixed',
      egress_sticky_key: '',
      egress_failover_enabled: mode === 'pool' && strategy === 'failover',
      egress_required: mode === 'default' ? false : required,
    }

    setIsSaving(true)
    try {
      const response = await updateChannel(channel.id, {
        setting: JSON.stringify(nextSettings),
      })
      if (!response.success) {
        toast.error(response.message || t('Failed to update channel'))
        return
      }

      toast.success(t('Egress line updated successfully'))
      await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.all })
      onOpenChange(false)
    } catch (error) {
      const message =
        error instanceof Error ? error.message : t('Failed to update channel')
      toast.error(message)
    } finally {
      setIsSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='sm:max-w-xl'>
        <DialogHeader>
          <DialogTitle className='flex items-center gap-2'>
            <Route className='size-4' />
            {t('Edit egress line')}
          </DialogTitle>
          <DialogDescription>
            {channel
              ? `${channel.name} · #${channel.id}`
              : t('Update channel egress policy')}
          </DialogDescription>
        </DialogHeader>

        <div className='grid gap-5 py-1'>
          <div className='grid gap-2'>
            <Label htmlFor='channel-egress-mode'>{t('Egress line')}</Label>
            <Select value={mode} onValueChange={handleModeChange}>
              <SelectTrigger id='channel-egress-mode' className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  <SelectItem value='default'>
                    {t('Do not specify egress')}
                  </SelectItem>
                  <SelectItem value='fixed'>
                    {t('Fixed egress node')}
                  </SelectItem>
                  <SelectItem value='pool'>{t('Egress pool')}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
            <p className='text-muted-foreground text-xs'>
              {t(
                'This setting only applies to this channel. Keep the default option to leave this channel on the normal route.'
              )}
            </p>
          </div>

          {mode === 'fixed' && (
            <div className='grid gap-2'>
              <Label htmlFor='channel-fixed-egress'>
                {t('Fixed egress node')}
              </Label>
              <Select
                value={egressIds[0] || ''}
                onValueChange={(value) => setEgressIds(value ? [value] : [])}
                disabled={
                  egressNodesQuery.isLoading || selectableNodes.length === 0
                }
              >
                <SelectTrigger id='channel-fixed-egress' className='w-full'>
                  <SelectValue
                    placeholder={
                      egressNodesQuery.isLoading
                        ? t('Loading...')
                        : t('Select egress node')
                    }
                  />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {selectableNodes.map((node) => (
                      <SelectItem key={node.id} value={node.id}>
                        {formatNodeLabel(node, t)}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <p className='text-muted-foreground text-xs'>
                {selectableNodes.length > 0
                  ? t(
                      'Enabled proxy egress lines and this node cluster-direct egress can be selected.'
                    )
                  : t(
                      'No selectable egress nodes. Wait for cluster discovery or enable one in system settings first.'
                    )}
              </p>
            </div>
          )}

          {mode === 'pool' && (
            <>
              <div className='grid gap-2'>
                <Label htmlFor='channel-egress-strategy'>
                  {t('Egress strategy')}
                </Label>
                <Select value={strategy} onValueChange={handleStrategyChange}>
                  <SelectTrigger
                    id='channel-egress-strategy'
                    className='w-full'
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    <SelectGroup>
                      {POOL_STRATEGIES.map((item) => (
                        <SelectItem key={item} value={item}>
                          {strategyLabel(item, t)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>

              <div className='grid gap-2'>
                <Label>{t('Egress pool nodes')}</Label>
                <MultiSelect
                  options={nodeOptions}
                  selected={egressIds}
                  onChange={(values) =>
                    setEgressIds(normalizeEgressIds('pool', values))
                  }
                  placeholder={
                    egressNodesQuery.isLoading
                      ? t('Loading...')
                      : t('Select egress nodes')
                  }
                  disabled={
                    egressNodesQuery.isLoading || selectableNodes.length === 0
                  }
                  maxVisibleChips={4}
                />
                <p className='text-muted-foreground text-xs'>
                  {selectableNodes.length > 0
                    ? t(
                        'Select at least two enabled proxy egress lines or this node cluster-direct egress.'
                      )
                    : t(
                        'No selectable egress nodes. Wait for cluster discovery or enable one in system settings first.'
                      )}
                </p>
              </div>
            </>
          )}

          {(mode === 'fixed' || mode === 'pool') && (
            <div className='flex items-center justify-between rounded-lg border p-3'>
              <div className='space-y-1'>
                <Label>{t('Require selected egress')}</Label>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'When enabled, requests fail instead of falling back if the selected egress is unavailable or over limit.'
                  )}
                </p>
              </div>
              <Switch checked={required} onCheckedChange={setRequired} />
            </div>
          )}
        </div>

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => onOpenChange(false)}
            disabled={isSaving}
          >
            {t('Cancel')}
          </Button>
          <Button onClick={handleSave} disabled={isSaving || !channel}>
            {isSaving && <Loader2 className='size-4 animate-spin' />}
            {t('Save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
