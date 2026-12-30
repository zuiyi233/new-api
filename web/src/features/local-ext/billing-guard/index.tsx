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
import { useMutation, useQuery } from '@tanstack/react-query'
import { Eye, PlayCircle, RefreshCw, ShieldAlert } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { StatusBadge } from '@/components/status-badge'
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
import { formatTimestampToDate } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { listCompensationTasks, runBillingGuardAudit } from './api'
import {
  CompensationDetailDialog,
  ConfirmAmountDialog,
  DismissCompensationDialog,
  ExecuteCompensationDialog,
} from './components/compensation-dialogs'
import { COMPENSATION_STATUSES, type CompensationTask } from './types'
import {
  canReviewCompensationTask,
  getCompensationStatusMeta,
} from './utils'

const PAGE_SIZE = 20

function formatOptionalTime(timestamp?: number): string {
  if (!timestamp || timestamp <= 0) return '-'
  return formatTimestampToDate(timestamp)
}

export function BillingGuard() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const isRoot = user?.role === ROLE.SUPER_ADMIN
  const [statusFilter, setStatusFilter] = useState('all')
  const [page, setPage] = useState(1)
  const [detailTask, setDetailTask] = useState<CompensationTask | null>(null)
  const [confirmTask, setConfirmTask] = useState<CompensationTask | null>(null)
  const [executeTask, setExecuteTask] = useState<CompensationTask | null>(null)
  const [dismissTask, setDismissTask] = useState<CompensationTask | null>(null)

  const query = useQuery({
    queryKey: ['local-ext', 'billing-guard', statusFilter, page],
    queryFn: async () => {
      const res = await listCompensationTasks({
        page,
        page_size: PAGE_SIZE,
        ...(statusFilter === 'all' ? {} : { status: statusFilter }),
      })
      if (!res.success || !res.data) {
        throw createServerError(
          res,
          t('Failed to load compensation tasks')
        )
      }
      return res.data
    },
    placeholderData: (prev) => prev,
    retry: false,
    meta: { errorToast: false },
  })

  const auditMutation = useMutation({
    mutationFn: async () => {
      const res = await runBillingGuardAudit()
      if (!res.success || !res.data) {
        throw createServerError(res, t('Failed to run audit'))
      }
      return res.data
    },
    onSuccess: (result) => {
      toast.success(
        t('Audit completed: {{created}} candidate(s) recorded from {{scanned}} log(s)', {
          created: result.created_count,
          scanned: result.scanned,
        })
      )
      void query.refetch()
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to run audit'))
    },
  })

  const tasks = query.data?.items ?? []
  const total = query.data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const loading = query.isPending || query.isFetching
  const errorMessage = query.isError
    ? getServerErrorMessage(query.error, t('Failed to load compensation tasks'))
    : null

  const canReview = canReviewCompensationTask

  const refresh = () => {
    void query.refetch()
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Billing Guard')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-4'>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Review failed-request compensation candidates. Only root administrators can confirm, execute, dismiss, or run the audit.'
            )}
          </p>
          {!isRoot ? (
            <div className='flex items-center gap-2 rounded-lg border px-3 py-2 text-sm'>
              <ShieldAlert className='size-4' aria-hidden='true' />
              {t('Root administrators only')}
            </div>
          ) : null}

          <div className='flex flex-wrap items-center gap-2'>
            <Select
              value={statusFilter}
              onValueChange={(value) => {
                setStatusFilter(value ?? 'all')
                setPage(1)
              }}
            >
              <SelectTrigger className='w-[220px]'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>{t('All statuses')}</SelectItem>
                {COMPENSATION_STATUSES.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {t(item.labelKey)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={refresh}
              disabled={loading}
            >
              <RefreshCw className='mr-2 size-3.5' aria-hidden='true' />
              {t('Refresh')}
            </Button>
            {isRoot ? (
              <Button
                type='button'
                size='sm'
                onClick={() => auditMutation.mutate()}
                disabled={auditMutation.isPending}
              >
                <PlayCircle className='mr-2 size-3.5' aria-hidden='true' />
                {auditMutation.isPending ? t('Processing...') : t('Run audit')}
              </Button>
            ) : null}
            <span className='text-muted-foreground ml-auto text-sm'>
              {t('Total')}: {total}
            </span>
          </div>

          {errorMessage ? (
            <div
              role='alert'
              className='border-destructive/40 bg-destructive/10 flex items-center justify-between gap-3 rounded-lg border px-4 py-3 text-sm'
            >
              <span className='text-destructive'>{errorMessage}</span>
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={refresh}
              >
                {t('Retry')}
              </Button>
            </div>
          ) : null}

          <div className='overflow-x-auto rounded-lg border'>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className='w-[70px]'>{t('ID')}</TableHead>
                  <TableHead>{t('Request ID')}</TableHead>
                  <TableHead className='w-[80px]'>{t('User ID')}</TableHead>
                  <TableHead className='w-[100px]'>{t('Amount')}</TableHead>
                  <TableHead className='w-[190px]'>{t('Status')}</TableHead>
                  <TableHead className='w-[170px]'>{t('Updated At')}</TableHead>
                  <TableHead className='min-w-[300px]'>{t('Actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {loading && tasks.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={7} className='text-muted-foreground h-24 text-center'>
                      {t('Loading...')}
                    </TableCell>
                  </TableRow>
                ) : null}
                {!loading && tasks.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={7} className='text-muted-foreground h-24 text-center'>
                      {t('No compensation candidates found')}
                    </TableCell>
                  </TableRow>
                ) : null}
                {tasks.map((task) => {
                  const meta = getCompensationStatusMeta(task.status)
                  return (
                    <TableRow key={task.id}>
                      <TableCell className='font-mono text-xs'>#{task.id}</TableCell>
                      <TableCell className='max-w-[260px] truncate font-mono text-xs' title={task.request_id}>
                        {task.request_id}
                      </TableCell>
                      <TableCell>{task.user_id}</TableCell>
                      <TableCell className='font-mono'>{task.amount}</TableCell>
                      <TableCell>
                        <StatusBadge
                          label={t(meta.labelKey)}
                          variant={meta.variant}
                          copyable={false}
                        />
                      </TableCell>
                      <TableCell className='text-xs'>
                        {formatOptionalTime(task.updated_at)}
                      </TableCell>
                      <TableCell>
                        <div className='flex flex-wrap gap-1'>
                          <Button
                            type='button'
                            size='sm'
                            variant='ghost'
                            onClick={() => setDetailTask(task)}
                          >
                            <Eye className='size-3.5' />
                            {t('View evidence')}
                          </Button>
                          {isRoot && canReview(task) ? (
                            <Button
                              type='button'
                              size='sm'
                              variant='outline'
                              onClick={() => setConfirmTask(task)}
                            >
                              {t('Confirm amount')}
                            </Button>
                          ) : null}
                          {isRoot && task.status === 'confirmed' ? (
                            <Button
                              type='button'
                              size='sm'
                              variant='destructive'
                              onClick={() => setExecuteTask(task)}
                            >
                              {t('Execute')}
                            </Button>
                          ) : null}
                          {isRoot && canReview(task) ? (
                            <Button
                              type='button'
                              size='sm'
                              variant='ghost'
                              onClick={() => setDismissTask(task)}
                            >
                              {t('Dismiss')}
                            </Button>
                          ) : null}
                        </div>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>

          <div className='flex items-center justify-between gap-2 text-sm'>
            <span className='text-muted-foreground'>
              {t('Page {{page}} of {{pages}}', { page, pages: totalPages })}
            </span>
            <div className='flex gap-2'>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={page <= 1 || loading}
                onClick={() => setPage((prev) => Math.max(1, prev - 1))}
              >
                {t('Previous')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={page >= totalPages || loading}
                onClick={() => setPage((prev) => prev + 1)}
              >
                {t('Next')}
              </Button>
            </div>
          </div>
        </div>
      </SectionPageLayout.Content>

      {detailTask ? (
        <CompensationDetailDialog
          key={detailTask.id}
          task={detailTask}
          open
          onOpenChange={(open) => {
            if (!open) setDetailTask(null)
          }}
          onChanged={refresh}
        />
      ) : null}
      {confirmTask ? (
        <ConfirmAmountDialog
          key={confirmTask.id}
          task={confirmTask}
          open
          onOpenChange={(open) => {
            if (!open) setConfirmTask(null)
          }}
          onChanged={refresh}
        />
      ) : null}
      {executeTask ? (
        <ExecuteCompensationDialog
          key={executeTask.id}
          task={executeTask}
          open
          onOpenChange={(open) => {
            if (!open) setExecuteTask(null)
          }}
          onChanged={refresh}
        />
      ) : null}
      {dismissTask ? (
        <DismissCompensationDialog
          key={dismissTask.id}
          task={dismissTask}
          open
          onOpenChange={(open) => {
            if (!open) setDismissTask(null)
          }}
          onChanged={refresh}
        />
      ) : null}
    </SectionPageLayout>
  )
}
