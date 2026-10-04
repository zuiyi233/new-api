/*
Copyright (C) 2023-2026 QuantumNous
*/
import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, CheckCircle2, RefreshCw, RotateCcw } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatTimestampToDate } from '@/lib/format'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import {
  ackBillingSettleAlert,
  getBillingSettleAlerts,
  retryBillingSettleAlert,
} from './api'
import type { BillingSettleAlert } from './types'

const DEFAULT_PAGE_SIZE = 20

function statusBadgeVariant(
  status: string
): 'destructive' | 'secondary' | 'outline' {
  if (status === 'abandoned') return 'destructive'
  if (status === 'pending' || status === 'funding_done') return 'secondary'
  return 'outline'
}

export function BillingAlertsTable() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [page, setPage] = useState(1)
  const [statusFilter, setStatusFilter] = useState<
    'abandoned' | 'pending' | 'all'
  >('abandoned')

  const query = useQuery({
    queryKey: ['billing-settle-alerts', page, statusFilter],
    queryFn: () =>
      getBillingSettleAlerts({
        page,
        page_size: DEFAULT_PAGE_SIZE,
        status: statusFilter,
      }),
  })

  const retryMutation = useMutation({
    mutationFn: (id: number) => retryBillingSettleAlert(id),
    onSuccess: (res) => {
      if (!res.success) {
        toast.error(res.message || t('Retry failed'))
        return
      }
      toast.success(t('Requeued for compensation'))
      void queryClient.invalidateQueries({ queryKey: ['billing-settle-alerts'] })
    },
    onError: () => toast.error(t('Retry failed')),
  })

  const ackMutation = useMutation({
    mutationFn: (id: number) =>
      ackBillingSettleAlert(id, 'manual reconcile in admin UI'),
    onSuccess: (res) => {
      if (!res.success) {
        toast.error(res.message || t('Acknowledge failed'))
        return
      }
      toast.success(t('Alert acknowledged'))
      void queryClient.invalidateQueries({ queryKey: ['billing-settle-alerts'] })
    },
    onError: () => toast.error(t('Acknowledge failed')),
  })

  const data = query.data?.data
  const items: BillingSettleAlert[] = data?.items ?? []
  const total = data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / DEFAULT_PAGE_SIZE))

  const summary = useMemo(
    () => ({
      abandoned: data?.abandoned_count ?? 0,
      pending: data?.pending_count ?? 0,
      windowDays: data?.scan_window_days ?? 30,
    }),
    [data]
  )

  if (query.isLoading) {
    return <LoadingState />
  }
  if (query.isError) {
    return (
      <ErrorState
        title={t('Failed to load billing settle alerts')}
        onRetry={() => void query.refetch()}
      />
    )
  }

  return (
    <div className='flex h-full min-h-0 flex-col gap-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div className='flex flex-wrap items-center gap-2 text-sm'>
          <Badge variant='destructive' className='gap-1'>
            <AlertTriangle className='size-3.5' />
            {t('Abandoned')}: {summary.abandoned}
          </Badge>
          <Badge variant='secondary'>
            {t('Pending compensation')}: {summary.pending}
          </Badge>
          <span className='text-muted-foreground'>
            {t('Scan window')}: {summary.windowDays} {t('days')}
          </span>
        </div>
        <div className='flex items-center gap-2'>
          <Select
            value={statusFilter}
            onValueChange={(v) => {
              setStatusFilter(v as 'abandoned' | 'pending' | 'all')
              setPage(1)
            }}
          >
            <SelectTrigger className='w-[180px]'>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='abandoned'>{t('Abandoned only')}</SelectItem>
              <SelectItem value='pending'>{t('Pending only')}</SelectItem>
              <SelectItem value='all'>{t('Pending + abandoned')}</SelectItem>
            </SelectContent>
          </Select>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => void query.refetch()}
          >
            <RefreshCw className='mr-1.5 size-4' />
            {t('Refresh')}
          </Button>
        </div>
      </div>

      <p className='text-muted-foreground text-sm'>
        {t(
          'Tasks whose submit-time settle failed after max automatic retries. Retry requeues compensation; Acknowledge marks resolved after manual reconcile.'
        )}
      </p>
      <p className='text-muted-foreground text-sm'>
        {data?.trigger_hint
          ? t(data.trigger_hint)
          : t(
              'Only async task submits with failed post-insert settle appear here. Chat/completions never create these alerts.'
            )}
      </p>

      {items.length === 0 ? (
        <EmptyState
          title={t('No billing settle alerts')}
          description={t(
            'Empty is normal: chat never writes here; video/Suno/etc. only appear if Insert OK but SettleBilling failed and retries exhausted (or still pending under Pending filter).'
          )}
        />
      ) : (
        <div className='min-h-0 flex-1 overflow-auto rounded-md border'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Task ID')}</TableHead>
                <TableHead>{t('User')}</TableHead>
                <TableHead>{t('Settle status')}</TableHead>
                <TableHead>{t('Quota')}</TableHead>
                <TableHead>{t('Attempts')}</TableHead>
                <TableHead>{t('Last error')}</TableHead>
                <TableHead>{t('Created')}</TableHead>
                <TableHead className='text-right'>{t('Actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((row) => (
                <TableRow key={row.id}>
                  <TableCell className='max-w-[160px] font-mono text-xs break-all'>
                    {row.task_id}
                  </TableCell>
                  <TableCell>{row.user_id}</TableCell>
                  <TableCell>
                    <Badge
                      variant={statusBadgeVariant(row.billing_settle_status)}
                    >
                      {row.billing_settle_status}
                    </Badge>
                  </TableCell>
                  <TableCell className='text-xs'>
                    {row.billing_pre_consumed} → {row.billing_settle_quota}
                    {row.quota ? ` (task ${row.quota})` : ''}
                  </TableCell>
                  <TableCell>{row.billing_settle_attempts}</TableCell>
                  <TableCell className='max-w-[240px] text-xs break-all'>
                    {row.billing_settle_last_err || '-'}
                  </TableCell>
                  <TableCell className='text-xs whitespace-nowrap'>
                    {row.created_at
                      ? formatTimestampToDate(row.created_at)
                      : '-'}
                  </TableCell>
                  <TableCell className='text-right'>
                    <div className='flex justify-end gap-1'>
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        disabled={
                          retryMutation.isPending || ackMutation.isPending
                        }
                        onClick={() => retryMutation.mutate(row.id)}
                        title={t('Retry compensation')}
                      >
                        <RotateCcw className='size-3.5' />
                      </Button>
                      {row.billing_settle_status === 'abandoned' && (
                        <Button
                          type='button'
                          size='sm'
                          variant='ghost'
                          disabled={
                            retryMutation.isPending || ackMutation.isPending
                          }
                          onClick={() => {
                            if (
                              !window.confirm(
                                t(
                                  'Mark this abandoned settle as manually reconciled?'
                                )
                              )
                            ) {
                              return
                            }
                            ackMutation.mutate(row.id)
                          }}
                          title={t('Acknowledge')}
                        >
                          <CheckCircle2 className='size-3.5' />
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      {totalPages > 1 && (
        <div className='flex items-center justify-end gap-2'>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={page <= 1}
            onClick={() => setPage((p) => Math.max(1, p - 1))}
          >
            {t('Previous')}
          </Button>
          <span className='text-muted-foreground text-sm'>
            {page} / {totalPages}
          </span>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={page >= totalPages}
            onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
          >
            {t('Next')}
          </Button>
        </div>
      )}
    </div>
  )
}
