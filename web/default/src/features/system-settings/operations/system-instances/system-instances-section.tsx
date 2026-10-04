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
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, RefreshCw, ServerCog, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { SettingsSection } from '../../components/settings-section'
import {
  deleteStaleSystemInstance,
  deleteStaleSystemInstances,
  listSystemInstances,
} from './api'
import type { SystemInstance, SystemInstanceStatus } from './types'

const INSTANCE_POLL_INTERVAL_MS = 30_000
const STATUS_CLASS_NAME: Record<SystemInstanceStatus, string> = {
  online:
    'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300',
  stale: 'bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300',
}

function getNodeName(instance: SystemInstance) {
  return instance.info?.node?.name || instance.node_name
}

function formatPercent(value?: number) {
  if (typeof value !== 'number' || Number.isNaN(value)) return '-'
  return `${new Intl.NumberFormat(undefined, {
    maximumFractionDigits: 1,
  }).format(value)}%`
}

function formatRuntime(instance: SystemInstance) {
  const runtime = instance.info?.runtime
  if (!runtime?.goos && !runtime?.goarch) return '-'
  return [runtime.goos, runtime.goarch].filter(Boolean).join('/')
}

function formatResource(value?: number) {
  return formatPercent(value)
}

type SystemInstancesTableProps = {
  instances: SystemInstance[]
  deletingNodeName: string | null
  isDeleting: boolean
  onDelete: (instance: SystemInstance) => void
}

function SystemInstancesTable({
  instances,
  deletingNodeName,
  isDeleting,
  onDelete,
}: SystemInstancesTableProps) {
  const { t } = useTranslation()

  return (
    <>
      <div className='divide-border overflow-hidden rounded-md border md:hidden'>
        {instances.map((instance) => {
          const isDeletingThis =
            isDeleting && deletingNodeName === instance.node_name
          const resources = instance.info?.resources

          return (
            <div
              key={instance.node_name}
              className='bg-card space-y-3 border-b p-3 last:border-b-0'
            >
              <div className='flex items-start justify-between gap-3'>
                <div className='min-w-0'>
                  <div className='truncate text-sm font-medium'>
                    {getNodeName(instance)}
                  </div>
                  <div className='text-muted-foreground truncate font-mono text-[11px]'>
                    {instance.info?.host?.hostname || instance.node_name}
                  </div>
                </div>
                <Badge
                  variant='secondary'
                  className={cn(
                    'shrink-0 gap-1.5',
                    STATUS_CLASS_NAME[instance.status]
                  )}
                >
                  <span
                    className={cn(
                      'size-1.5 rounded-full',
                      instance.status === 'stale'
                        ? 'bg-amber-500'
                        : 'bg-emerald-500'
                    )}
                    aria-hidden='true'
                  />
                  {t(instance.status)}
                </Badge>
              </div>

              <dl className='grid grid-cols-2 gap-x-4 gap-y-2 text-xs'>
                {[
                  [
                    t('Role'),
                    t(instance.info?.role?.is_master ? 'master' : 'worker'),
                  ],
                  [t('Runtime'), formatRuntime(instance)],
                  [t('CPU'), formatResource(resources?.cpu?.usage_percent)],
                  [
                    t('Memory'),
                    formatResource(resources?.memory?.usage_percent),
                  ],
                  [t('Started'), formatTimestampToDate(instance.started_at)],
                  [
                    t('Last seen'),
                    formatTimestampToDate(instance.last_seen_at),
                  ],
                ].map(([label, value]) => (
                  <div key={label} className='min-w-0'>
                    <dt className='text-muted-foreground'>{label}</dt>
                    <dd className='truncate font-medium' title={value}>
                      {value}
                    </dd>
                  </div>
                ))}
              </dl>

              {instance.status === 'stale' && (
                <div className='flex justify-end'>
                  <Button
                    type='button'
                    variant='destructive'
                    size='sm'
                    onClick={() => onDelete(instance)}
                    disabled={isDeleting || isDeletingThis}
                  >
                    {isDeletingThis ? (
                      <Loader2
                        data-icon='inline-start'
                        className='animate-spin'
                      />
                    ) : (
                      <Trash2 data-icon='inline-start' />
                    )}
                    {t('Delete stale instance')}
                  </Button>
                </div>
              )}
            </div>
          )
        })}
      </div>

      <div className='hidden overflow-x-auto rounded-md border md:block'>
        <Table className='min-w-[860px]'>
          <TableHeader>
            <TableRow className='bg-muted/40 hover:bg-muted/40'>
              <TableHead className='h-9 min-w-[220px] px-4 text-xs'>
                {t('Instances')}
              </TableHead>
              <TableHead className='h-9 w-[100px] text-xs'>
                {t('Status')}
              </TableHead>
              <TableHead className='h-9 w-[100px] text-xs'>
                {t('Role')}
              </TableHead>
              <TableHead className='h-9 w-[90px] text-xs'>{t('CPU')}</TableHead>
              <TableHead className='h-9 w-[90px] text-xs'>
                {t('Memory')}
              </TableHead>
              <TableHead className='h-9 w-[110px] text-xs'>
                {t('Runtime')}
              </TableHead>
              <TableHead className='h-9 w-[170px] text-xs'>
                {t('Started')}
              </TableHead>
              <TableHead className='h-9 w-[170px] text-xs'>
                {t('Last seen')}
              </TableHead>
              <TableHead className='h-9 w-[80px] pr-4 text-right text-xs'>
                {t('Actions')}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {instances.map((instance) => {
              const isDeletingThis =
                isDeleting && deletingNodeName === instance.node_name
              const resources = instance.info?.resources
              return (
                <TableRow key={instance.node_name}>
                  <TableCell className='px-4 py-2.5 align-middle'>
                    <div className='min-w-0'>
                      <div className='truncate text-sm font-medium'>
                        {getNodeName(instance)}
                      </div>
                      <div className='text-muted-foreground truncate font-mono text-[11px]'>
                        {instance.info?.host?.hostname || instance.node_name}
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className='py-2.5 align-middle'>
                    <Badge
                      variant='secondary'
                      className={cn(
                        'gap-1.5',
                        STATUS_CLASS_NAME[instance.status]
                      )}
                    >
                      <span
                        className={cn(
                          'size-1.5 rounded-full',
                          instance.status === 'stale'
                            ? 'bg-amber-500'
                            : 'bg-emerald-500'
                        )}
                        aria-hidden='true'
                      />
                      {t(instance.status)}
                    </Badge>
                  </TableCell>
                  <TableCell className='py-2.5 align-middle text-sm'>
                    {t(instance.info?.role?.is_master ? 'master' : 'worker')}
                  </TableCell>
                  <TableCell className='py-2.5 align-middle font-mono text-xs'>
                    {formatResource(resources?.cpu?.usage_percent)}
                  </TableCell>
                  <TableCell className='py-2.5 align-middle font-mono text-xs'>
                    {formatResource(resources?.memory?.usage_percent)}
                  </TableCell>
                  <TableCell className='py-2.5 align-middle font-mono text-xs'>
                    {formatRuntime(instance)}
                  </TableCell>
                  <TableCell className='text-muted-foreground py-2.5 align-middle text-xs whitespace-nowrap'>
                    {formatTimestampToDate(instance.started_at)}
                  </TableCell>
                  <TableCell
                    className='text-muted-foreground py-2.5 align-middle text-xs whitespace-nowrap'
                    title={formatTimestampToDate(instance.last_seen_at)}
                  >
                    {formatTimestampToDate(instance.last_seen_at)}
                  </TableCell>
                  <TableCell className='py-2.5 pr-4 text-right align-middle'>
                    {instance.status === 'stale' ? (
                      <Button
                        type='button'
                        variant='destructive'
                        size='icon-sm'
                        title={t('Delete stale instance')}
                        aria-label={t('Delete stale instance')}
                        onClick={() => onDelete(instance)}
                        disabled={isDeleting || isDeletingThis}
                      >
                        {isDeletingThis ? (
                          <Loader2 className='size-3.5 animate-spin' />
                        ) : (
                          <Trash2 className='size-3.5' />
                        )}
                      </Button>
                    ) : (
                      <span className='text-muted-foreground text-xs'>-</span>
                    )}
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
    </>
  )
}

export function SystemInstancesSection() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [deleteTarget, setDeleteTarget] = useState<SystemInstance | null>(null)
  const [deleteAllConfirmOpen, setDeleteAllConfirmOpen] = useState(false)
  const [deletingNodeName, setDeletingNodeName] = useState<string | null>(null)

  const instancesQuery = useQuery({
    queryKey: ['system-info', 'instances', t],
    queryFn: async () => {
      const response = await listSystemInstances()
      if (!response.success || !Array.isArray(response.data)) {
        throw new Error(response.message || t('We could not load instances.'))
      }
      return response.data
    },
    staleTime: INSTANCE_POLL_INTERVAL_MS,
    refetchInterval: INSTANCE_POLL_INTERVAL_MS,
    retry: false,
  })

  const instances = instancesQuery.data ?? []
  const staleInstances = instances.filter(
    (instance) => instance.status === 'stale'
  )

  const invalidateInstances = async () => {
    await queryClient.invalidateQueries({
      queryKey: ['system-info', 'instances'],
    })
  }

  const deleteOneMutation = useMutation({
    mutationFn: async (nodeName: string) => {
      const response = await deleteStaleSystemInstance(nodeName)
      if (!response.success) {
        throw new Error(response.message || t('Delete failed'))
      }
      return response
    },
    onMutate: (nodeName) => setDeletingNodeName(nodeName),
    onSuccess: async () => {
      toast.success(t('Deleted stale instance'))
      setDeleteTarget(null)
      await invalidateInstances()
    },
    onError: (error) => {
      toast.error(error instanceof Error ? error.message : t('Delete failed'))
      void invalidateInstances()
    },
    onSettled: () => setDeletingNodeName(null),
  })

  const deleteAllMutation = useMutation({
    mutationFn: async () => {
      const response = await deleteStaleSystemInstances()
      if (!response.success) {
        throw new Error(response.message || t('Delete failed'))
      }
      return response
    },
    onSuccess: async (response) => {
      toast.success(
        t('Deleted {{count}} stale instances', {
          count: response.data?.deleted_count ?? 0,
        })
      )
      setDeleteAllConfirmOpen(false)
      await invalidateInstances()
    },
    onError: (error) => {
      toast.error(error instanceof Error ? error.message : t('Delete failed'))
    },
  })

  const isDeleting =
    deletingNodeName !== null ||
    deleteOneMutation.isPending ||
    deleteAllMutation.isPending

  let content: React.ReactNode
  if (instancesQuery.isLoading) {
    content = (
      <div className='space-y-2 p-4'>
        {[1, 2, 3].map((key) => (
          <Skeleton key={key} className='h-9 w-full rounded-md' />
        ))}
      </div>
    )
  } else if (instancesQuery.isError) {
    content = (
      <ErrorState
        className='min-h-[220px]'
        title={t('We could not load instances.')}
        description={
          instancesQuery.error instanceof Error
            ? instancesQuery.error.message
            : undefined
        }
        onRetry={() => void instancesQuery.refetch()}
      />
    )
  } else if (instances.length === 0) {
    content = (
      <div className='text-muted-foreground flex min-h-[180px] flex-col items-center justify-center gap-2 p-6 text-center text-sm'>
        <ServerCog className='size-6' aria-hidden='true' />
        <span>{t('No instances have reported yet.')}</span>
      </div>
    )
  } else {
    content = (
      <SystemInstancesTable
        instances={instances}
        deletingNodeName={deletingNodeName}
        isDeleting={isDeleting}
        onDelete={setDeleteTarget}
      />
    )
  }

  return (
    <SettingsSection
      title={t('System instances')}
      description={t(
        'Nodes reporting from this deployment and their latest heartbeat.'
      )}
    >
      <div className='space-y-3'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <span className='text-muted-foreground text-xs' aria-live='polite'>
            {t('Auto-refreshing every {{seconds}}s', {
              seconds: INSTANCE_POLL_INTERVAL_MS / 1000,
            })}
          </span>
          <div className='flex flex-wrap gap-2'>
            {staleInstances.length > 0 && (
              <Button
                type='button'
                variant='destructive'
                size='sm'
                disabled={isDeleting}
                onClick={() => setDeleteAllConfirmOpen(true)}
              >
                {deleteAllMutation.isPending ? (
                  <Loader2 data-icon='inline-start' className='animate-spin' />
                ) : (
                  <Trash2 data-icon='inline-start' />
                )}
                {t('Delete all stale')}
              </Button>
            )}
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={instancesQuery.isFetching}
              onClick={() => void instancesQuery.refetch()}
            >
              <RefreshCw
                data-icon='inline-start'
                className={cn(instancesQuery.isFetching && 'animate-spin')}
              />
              {instancesQuery.isFetching ? t('Refreshing...') : t('Refresh')}
            </Button>
          </div>
        </div>
        <div aria-busy={instancesQuery.isFetching}>{content}</div>
      </div>

      <ConfirmDialog
        open={deleteAllConfirmOpen}
        onOpenChange={setDeleteAllConfirmOpen}
        title={t('Delete stale instances')}
        desc={t(
          'Delete {{count}} stale instance records? Online instances will not be deleted.',
          { count: staleInstances.length }
        )}
        destructive
        isLoading={deleteAllMutation.isPending}
        confirmText={
          deleteAllMutation.isPending ? t('Deleting...') : t('Delete')
        }
        handleConfirm={() => deleteAllMutation.mutate()}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null)
        }}
        title={t('Delete stale instance')}
        desc={
          deleteTarget
            ? t(
                'Delete stale instance "{{name}}"? If it has reported again, it will not be deleted.',
                { name: getNodeName(deleteTarget) }
              )
            : ''
        }
        destructive
        isLoading={deleteOneMutation.isPending}
        confirmText={
          deleteOneMutation.isPending ? t('Deleting...') : t('Delete')
        }
        handleConfirm={() => {
          if (deleteTarget) {
            deleteOneMutation.mutate(deleteTarget.node_name)
          }
        }}
      />
    </SettingsSection>
  )
}
