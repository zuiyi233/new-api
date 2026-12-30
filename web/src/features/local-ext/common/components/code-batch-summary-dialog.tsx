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
import { useQuery } from '@tanstack/react-query'
import { FileDown, RefreshCw } from 'lucide-react'
import { type ReactNode, useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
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
import { api } from '@/lib/api'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { formatTimestampToDate } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'

import { downloadTextAsFile } from '../lib/download'

type BatchSummary = {
  batch_no: string
  total_count: number
  available_count: number
  enabled_count: number
  disabled_count: number
  used_count: number
  exhausted_count: number
  expired_count: number
  latest_created_at: number
}

type BatchSummaryDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  apiBasePath: string
  codeType: 'registration_code' | 'subscription_code' | 'redemption'
}

type BatchColumn = {
  key: keyof BatchSummary
  label: string
  render?: (row: BatchSummary) => ReactNode
}

const SKELETON_KEYS = [
  'batch-skeleton-1',
  'batch-skeleton-2',
  'batch-skeleton-3',
  'batch-skeleton-4',
  'batch-skeleton-5',
]

const EMPTY_BATCHES: BatchSummary[] = []

function extractBatchSummaries(data: unknown): BatchSummary[] {
  if (Array.isArray(data)) {
    return data as BatchSummary[]
  }
  if (data && typeof data === 'object' && 'items' in data) {
    const items = (data as { items?: unknown }).items
    if (Array.isArray(items)) {
      return items as BatchSummary[]
    }
  }
  return []
}

export function CodeBatchSummaryDialog(props: BatchSummaryDialogProps) {
  const { t } = useTranslation()

  const { data, isFetching, refetch } = useQuery({
    queryKey: ['local-ext', 'batch-summary', props.apiBasePath],
    queryFn: async () => {
      const res = await api.get(`${props.apiBasePath}/batches?limit=100`)
      const payload = res.data as {
        success?: boolean
        message?: string
        data?: unknown
      }
      if (!payload?.success) {
        throw createServerError(payload, t('Failed to load batch summary'))
      }
      return extractBatchSummaries(payload.data)
    },
    enabled: props.open,
  })

  const rows = data ?? EMPTY_BATCHES

  const handleCopyBatchNo = useCallback(
    async (batchNo: string) => {
      const copied = await copyToClipboard(batchNo)
      if (copied) {
        toast.success(t('Batch number copied to clipboard'))
      } else {
        toast.error(t('Failed to copy batch number'))
      }
    },
    [t]
  )

  const handleExport = () => {
    if (!rows.length) {
      toast.error(t('No batch summary to export'))
      return
    }
    const headers: (keyof BatchSummary)[] = [
      'batch_no',
      'total_count',
      'available_count',
      'enabled_count',
      'disabled_count',
      'used_count',
      'exhausted_count',
      'expired_count',
      'latest_created_at',
    ]
    const csvRows = [
      headers.join(','),
      ...rows.map((item) =>
        headers
          .map((key) => {
            let value: unknown = item[key] ?? ''
            if (key === 'latest_created_at' && item[key]) {
              value = formatTimestampToDate(item[key])
            }
            return `"${String(value).replaceAll('"', '""')}"`
          })
          .join(',')
      ),
    ]
    downloadTextAsFile(csvRows.join('\n'), `${props.codeType}-batch-summaries.csv`)
    toast.success(t('Batch summary exported'))
  }

  const columns = useMemo<BatchColumn[]>(() => {
    const baseColumns: BatchColumn[] = [
      {
        key: 'batch_no',
        label: t('Batch No'),
        render: (row) =>
          row.batch_no ? (
            <Button
              type='button'
              variant='link'
              size='sm'
              className='h-auto p-0'
              onClick={() => {
                void handleCopyBatchNo(row.batch_no)
              }}
            >
              {row.batch_no}
            </Button>
          ) : (
            '-'
          ),
      },
      { key: 'total_count', label: t('Total') },
      { key: 'available_count', label: t('Available') },
      { key: 'enabled_count', label: t('Enabled') },
      { key: 'disabled_count', label: t('Disabled') },
    ]

    const optionalColumns: BatchColumn[] = []
    if (props.codeType !== 'registration_code') {
      optionalColumns.push({ key: 'used_count', label: t('Used') })
    }
    if (props.codeType !== 'redemption') {
      optionalColumns.push({ key: 'exhausted_count', label: t('Exhausted') })
    }

    const trailingColumns: BatchColumn[] = [
      { key: 'expired_count', label: t('Expired') },
      {
        key: 'latest_created_at',
        label: t('Latest Created'),
        render: (row) =>
          row.latest_created_at
            ? formatTimestampToDate(row.latest_created_at)
            : '-',
      },
    ]

    return [...baseColumns, ...optionalColumns, ...trailingColumns]
  }, [props.codeType, handleCopyBatchNo, t])

  let content: ReactNode
  if (isFetching) {
    content = (
      <div className='space-y-2'>
        {SKELETON_KEYS.map((key) => (
          <Skeleton key={key} className='h-8 w-full' />
        ))}
      </div>
    )
  } else if (rows.length === 0) {
    content = (
      <p className='text-muted-foreground py-8 text-center'>
        {t('No batch data')}
      </p>
    )
  } else {
    content = (
      <div className='max-h-[400px] overflow-auto rounded-md border'>
        <Table>
          <TableHeader>
            <TableRow>
              {columns.map((col) => (
                <TableHead key={col.key}>{col.label}</TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.batch_no || String(row.latest_created_at)}>
                {columns.map((col) => (
                  <TableCell key={col.key}>
                    {col.render
                      ? col.render(row)
                      : String(row[col.key] ?? '-')}
                  </TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    )
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Batch Summary')}
      description={t(
        'Overview of recent batches by current filter criteria. Click batch number to copy.'
      )}
      contentClassName='sm:max-w-4xl'
      footer={
        <>
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={handleExport}
            disabled={!rows.length}
          >
            <FileDown className='mr-1 h-3 w-3' />
            {t('Export CSV')}
          </Button>
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={() => {
              void refetch()
            }}
            disabled={isFetching}
          >
            <RefreshCw className='mr-1 h-3 w-3' />
            {t('Refresh')}
          </Button>
        </>
      }
    >
      {content}
    </Dialog>
  )
}
