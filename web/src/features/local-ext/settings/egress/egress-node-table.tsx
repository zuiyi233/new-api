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
import { useMemo, useState } from 'react'
import { Activity, Edit, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  useDeleteEgressNode,
  useDeleteEgressNodes,
  useProbeEgressNode,
} from './hooks'
import type { EgressNode } from './types'

type EgressNodeTableProps = {
  nodes: EgressNode[]
  loading?: boolean
  onEdit: (node: EgressNode) => void
}

function formatUnixTime(timestamp: number): string {
  if (!Number.isFinite(timestamp) || timestamp <= 0) return '-'
  return new Date(timestamp * 1000).toLocaleString()
}

function formatLimit(value: number, unit: string): string {
  return value > 0 ? `${value} ${unit}` : '-'
}

function getRuntimeStatusLabelKey(status: string): string {
  switch (status) {
    case 'disabled':
      return 'Disabled'
    case 'cooling':
      return 'Cooling down'
    case 'missing_proxy':
      return 'Proxy missing'
    case 'cluster_direct':
      return 'Cluster direct'
    case 'offline':
      return 'Offline'
    case 'available':
      return 'Available'
    default:
      return 'Unknown'
  }
}

function getSourceLabelKey(source: EgressNode['source']): string {
  switch (source) {
    case 'auto_discovered':
      return 'Auto discovered'
    case 'manual':
      return 'Manual'
    case 'imported':
      return 'Imported'
    default:
      return 'Unknown'
  }
}

function getRuntimeStatusRank(status: string): number {
  switch (status) {
    case 'cluster_direct':
    case 'available':
      return 0
    case 'cooling':
      return 1
    case 'missing_proxy':
      return 2
    case 'disabled':
      return 3
    case 'offline':
      return 4
    default:
      return 5
  }
}

function getProbeUnsupportedLabelKey(node: EgressNode): string {
  if (node.runtime_status === 'offline') {
    return 'Cannot probe while offline'
  }
  if (node.source === 'auto_discovered' && !node.proxy_configured) {
    return 'Probed by its own node'
  }
  if (!node.proxy_configured && !node.health_check_url) {
    return 'Configure a proxy or health check URL to probe'
  }
  return 'Cannot probe from this node'
}

function isLegacyAutoDiscoveredNodeID(id: string): boolean {
  const normalized = id.trim().toLowerCase()
  if (normalized === 'default-node') return true
  if (normalized.length !== 12 && normalized.length !== 64) return false
  return /^[0-9a-f]+$/.test(normalized)
}

function getProxyLabelKey(node: EgressNode): string {
  if (node.proxy_configured) return 'Proxy configured'
  if (node.source === 'auto_discovered') return 'Cluster direct'
  return 'Direct'
}

function isHistoricalAutoDiscoveredNode(node: EgressNode): boolean {
  return (
    node.source === 'auto_discovered' &&
    node.runtime_status === 'offline' &&
    isLegacyAutoDiscoveredNodeID(node.id)
  )
}

export function EgressNodeTable(props: EgressNodeTableProps) {
  const { t } = useTranslation()
  const deleteMutation = useDeleteEgressNode()
  const deleteManyMutation = useDeleteEgressNodes()
  const probeMutation = useProbeEgressNode()
  const [pendingDelete, setPendingDelete] = useState<EgressNode | null>(null)
  const [pendingHistoricalCleanup, setPendingHistoricalCleanup] =
    useState(false)

  const historicalNodes = useMemo(
    () => props.nodes.filter(isHistoricalAutoDiscoveredNode),
    [props.nodes]
  )

  const sortedNodes = useMemo(
    () =>
      [...props.nodes].sort((a, b) => {
        if (a.enabled !== b.enabled) return a.enabled ? -1 : 1
        const statusRank =
          getRuntimeStatusRank(a.runtime_status) -
          getRuntimeStatusRank(b.runtime_status)
        if (statusRank !== 0) return statusRank
        if (a.last_seen_at !== b.last_seen_at) return b.last_seen_at - a.last_seen_at
        return a.name.localeCompare(b.name)
      }),
    [props.nodes]
  )

  const handleDelete = async () => {
    if (!pendingDelete) return
    await deleteMutation.mutateAsync(pendingDelete.id)
    setPendingDelete(null)
  }

  const handleHistoricalCleanup = async () => {
    const ids = historicalNodes.map((node) => node.id)
    if (ids.length === 0) return
    await deleteManyMutation.mutateAsync(ids)
    setPendingHistoricalCleanup(false)
  }

  return (
    <>
      {historicalNodes.length > 0 ? (
        <div className='bg-muted/40 mb-3 flex flex-col gap-3 rounded-md border p-3 sm:flex-row sm:items-center sm:justify-between'>
          <div className='text-sm'>
            <div className='font-medium'>
              {t('{{count}} historical offline node(s)', {
                count: historicalNodes.length,
              })}
            </div>
            <div className='text-muted-foreground mt-1'>
              {t(
                'These are old auto-discovered container IDs kept for audit. They are offline and cannot be selected by channels.'
              )}
            </div>
          </div>
          <Button
            type='button'
            variant='outline'
            onClick={() => setPendingHistoricalCleanup(true)}
            disabled={deleteManyMutation.isPending}
          >
            <Trash2 className='mr-2 h-4 w-4' />
            {t('Clean historical nodes')}
          </Button>
        </div>
      ) : null}

      <div className='overflow-x-auto rounded-md border'>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className='min-w-52'>{t('Egress node')}</TableHead>
              <TableHead>{t('Status')}</TableHead>
              <TableHead>{t('Line')}</TableHead>
              <TableHead>{t('Public IP')}</TableHead>
              <TableHead>{t('Proxy')}</TableHead>
              <TableHead>{t('Limits')}</TableHead>
              <TableHead>{t('Last heartbeat')}</TableHead>
              <TableHead className='w-24 text-right'>{t('Actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {props.loading && (
              <TableRow>
                <TableCell colSpan={8} className='h-24 text-center'>
                  {t('Loading...')}
                </TableCell>
              </TableRow>
            )}
            {!props.loading && sortedNodes.length === 0 && (
              <TableRow>
                <TableCell colSpan={8} className='h-24 text-center'>
                  {t(
                    'No cluster nodes discovered yet. Check NODE_NAME on each node or add a manual external egress.'
                  )}
                </TableCell>
              </TableRow>
            )}
            {!props.loading &&
              sortedNodes.map((node) => (
                <TableRow key={node.id}>
                  <TableCell>
                    <div className='min-w-0 space-y-1'>
                      <div className='font-medium'>{node.name || node.id}</div>
                      <div className='text-muted-foreground font-mono text-xs'>
                        {node.id}
                      </div>
                      {node.cluster_node_name ? (
                        <div className='text-muted-foreground truncate text-xs'>
                          {node.cluster_node_name}
                        </div>
                      ) : null}
                    </div>
                  </TableCell>
                  <TableCell>
                    <div className='flex flex-wrap gap-1.5'>
                      <Badge variant={node.enabled ? 'default' : 'secondary'}>
                        {node.enabled ? t('Enabled') : t('Disabled')}
                      </Badge>
                      <Badge variant={node.cooling ? 'destructive' : 'outline'}>
                        {t(getRuntimeStatusLabelKey(node.runtime_status))}
                      </Badge>
                      <Badge variant='outline'>
                        {t(getSourceLabelKey(node.source))}
                      </Badge>
                      {isHistoricalAutoDiscoveredNode(node) ? (
                        <Badge variant='secondary'>{t('Historical')}</Badge>
                      ) : null}
                    </div>
                    {node.cooling ? (
                      <div className='text-muted-foreground mt-1 text-xs'>
                        {t('Retry after {{seconds}}s', {
                          seconds: node.cooldown_remaining_seconds,
                        })}
                      </div>
                    ) : null}
                  </TableCell>
                  <TableCell>
                    <div className='space-y-1'>
                      <div>{node.region || '-'}</div>
                      <div className='text-muted-foreground text-xs'>
                        {t('Weight')}: {node.weight}
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className='font-mono text-xs'>
                    <div>{node.detected_public_ip || '-'}</div>
                    {node.last_probe_at > 0 ? (
                      <div className='text-muted-foreground mt-1 font-sans text-xs'>
                        {node.last_probe_success
                          ? t('Probe passed')
                          : t('Probe failed')}
                        {node.last_probe_status_code > 0
                          ? ` · ${node.last_probe_status_code}`
                          : ''}
                      </div>
                    ) : null}
                    {!node.probe_supported ? (
                      <div className='text-muted-foreground mt-1 font-sans text-xs'>
                        {t(getProbeUnsupportedLabelKey(node))}
                      </div>
                    ) : null}
                  </TableCell>
                  <TableCell>
                    <Badge
                      variant={
                        node.proxy_configured || node.source === 'auto_discovered'
                          ? 'default'
                          : 'secondary'
                      }
                      className={cn(!node.proxy_configured && 'font-normal')}
                    >
                      {t(getProxyLabelKey(node))}
                    </Badge>
                  </TableCell>
                  <TableCell>
                    <div className='text-muted-foreground space-y-0.5 text-xs'>
                      <div>
                        {t('Concurrency')}:{' '}
                        {node.max_concurrency > 0
                          ? t(
                              '{{current}}/{{limit}}, {{remaining}} remaining',
                              {
                                current: node.concurrency_inflight,
                                limit: node.max_concurrency,
                                remaining: node.concurrency_remaining,
                              }
                            )
                          : formatLimit(node.max_concurrency, '')}
                      </div>
                      <div>
                        {t('Per second')}:{' '}
                        {node.max_rps > 0
                          ? t(
                              '{{current}}/{{limit}} {{unit}}, {{remaining}} remaining',
                              {
                                current: node.rps_current,
                                limit: node.max_rps,
                                remaining: node.rps_remaining,
                                unit: t('requests/s'),
                              }
                            )
                          : formatLimit(node.max_rps, t('requests/s'))}
                      </div>
                      <div>
                        {t('Per minute')}:{' '}
                        {node.max_rpm > 0
                          ? t(
                              '{{current}}/{{limit}} {{unit}}, {{remaining}} remaining',
                              {
                                current: node.rpm_current,
                                limit: node.max_rpm,
                                remaining: node.rpm_remaining,
                                unit: t('requests/min'),
                              }
                            )
                          : formatLimit(node.max_rpm, t('requests/min'))}
                      </div>
                      <div>
                        {t('Limit hits')}: {node.limit_hit_count}
                      </div>
                      <div>
                        {t('Failures')}: {node.failure_count}
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className='text-muted-foreground text-xs'>
                    {formatUnixTime(node.last_seen_at)}
                  </TableCell>
                  <TableCell>
                    <div className='flex justify-end gap-1'>
                      <Button
                        type='button'
                        variant='ghost'
                        size='icon'
                        onClick={() => probeMutation.mutate(node.id)}
                        disabled={probeMutation.isPending || !node.probe_supported}
                        title={
                          node.probe_supported
                            ? t('Probe egress')
                            : t(getProbeUnsupportedLabelKey(node))
                        }
                      >
                        <Activity className='h-4 w-4' />
                      </Button>
                      <Button
                        type='button'
                        variant='ghost'
                        size='icon'
                        onClick={() => props.onEdit(node)}
                        title={t('Edit')}
                      >
                        <Edit className='h-4 w-4' />
                      </Button>
                      <Button
                        type='button'
                        variant='ghost'
                        size='icon'
                        onClick={() => setPendingDelete(node)}
                        title={t('Delete')}
                      >
                        <Trash2 className='text-destructive h-4 w-4' />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
          </TableBody>
        </Table>
      </div>

      <ConfirmDialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => {
          if (!open) setPendingDelete(null)
        }}
        title={t('Delete egress node?')}
        desc={t(
          'Channels using this egress node will fall back according to their egress policy.'
        )}
        confirmText={t('Delete')}
        destructive
        isLoading={deleteMutation.isPending}
        handleConfirm={handleDelete}
      />

      <ConfirmDialog
        open={pendingHistoricalCleanup}
        onOpenChange={setPendingHistoricalCleanup}
        title={t('Clean historical egress nodes?')}
        desc={t(
          'This will delete {{count}} offline auto-discovered historical node(s). Current stable nodes and manual egress nodes will not be deleted.',
          { count: historicalNodes.length }
        )}
        confirmText={t('Clean')}
        destructive
        isLoading={deleteManyMutation.isPending}
        handleConfirm={handleHistoricalCleanup}
      />
    </>
  )
}
