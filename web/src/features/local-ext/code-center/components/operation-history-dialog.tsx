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
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { downloadTextAsFile } from '@/features/local-ext/common/lib/download'
import { formatTimestampToDate } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'

import {
  createOperationHistoryExportLog,
  getOperationHistory,
} from '../api'
import type {
  CodeOperationLog,
  GetOperationHistoryParams,
  OperationHistoryPage,
} from '../types'

const OPERATION_TYPE_OPTIONS = [
  'create',
  'update',
  'delete',
  'batch_status',
  'batch_delete',
  'import_preview',
  'import',
  'export',
] as const

const RESULT_OPTIONS = ['success', 'failed', 'partial'] as const

const EMPTY_HISTORY: OperationHistoryPage = {
  items: [],
  total: 0,
  page: 1,
  page_size: 20,
}

type AppliedFilters = {
  keyword: string
  operation_type: string
  result: string
  batch_no: string
  operator_id: string
  created_from?: number
  created_to?: number
}

const EMPTY_FILTERS: AppliedFilters = {
  keyword: '',
  operation_type: '',
  result: '',
  batch_no: '',
  operator_id: '',
}

type OperationHistoryDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  codeType: string
}

function getResultKey(record: CodeOperationLog): 'success' | 'failed' | 'partial' {
  if (record.success_count > 0 && record.failed_count > 0) return 'partial'
  if (record.failed_count > 0) return 'failed'
  return 'success'
}

function getResultLabelKey(result: 'success' | 'failed' | 'partial'): string {
  if (result === 'partial') return 'Partial'
  if (result === 'failed') return 'Failed'
  return 'Success'
}

function getOperationTypeLabelKey(type: string): string {
  switch (type) {
    case 'create':
      return 'Create'
    case 'update':
      return 'Update'
    case 'delete':
      return 'Delete'
    case 'batch_status':
      return 'Batch Status Update'
    case 'batch_delete':
      return 'Batch Delete'
    case 'import_preview':
      return 'Import Preview'
    case 'import':
      return 'Import'
    case 'export':
      return 'Export'
    default:
      return type
  }
}

function getOperationBadgeVariant(
  type: string
): 'default' | 'secondary' | 'outline' | 'destructive' {
  switch (type) {
    case 'create':
    case 'import':
      return 'default'
    case 'delete':
    case 'batch_delete':
      return 'destructive'
    case 'batch_status':
    case 'import_preview':
      return 'outline'
    default:
      return 'secondary'
  }
}

function getResultBadgeVariant(
  result: 'success' | 'failed' | 'partial'
): 'default' | 'destructive' | 'outline' {
  if (result === 'failed') return 'destructive'
  if (result === 'partial') return 'outline'
  return 'default'
}

function formatDetailText(value: string): string {
  if (!value?.trim()) return '-'
  try {
    return JSON.stringify(JSON.parse(value), null, 2)
  } catch {
    return value
  }
}

function toTimestamp(date?: Date): number | undefined {
  if (!date) return undefined
  return Math.floor(date.getTime() / 1000)
}

export function OperationHistoryDialog(props: OperationHistoryDialogProps) {
  const { t } = useTranslation()
  const pageSize = 20

  const [page, setPage] = useState(1)
  const [detailRecord, setDetailRecord] = useState<CodeOperationLog | null>(
    null
  )
  const [keyword, setKeyword] = useState('')
  const [operationType, setOperationType] = useState('')
  const [result, setResult] = useState('')
  const [batchNo, setBatchNo] = useState('')
  const [operatorId, setOperatorId] = useState('')
  const [createdFrom, setCreatedFrom] = useState<Date | undefined>(undefined)
  const [createdTo, setCreatedTo] = useState<Date | undefined>(undefined)
  const [appliedFilters, setAppliedFilters] =
    useState<AppliedFilters>(EMPTY_FILTERS)

  const { data, isFetching } = useQuery({
    queryKey: [
      'local-ext',
      'code-center-history',
      props.codeType,
      page,
      pageSize,
      appliedFilters,
    ],
    queryFn: async () => {
      const params: GetOperationHistoryParams = {
        p: page,
        page_size: pageSize,
        code_type: props.codeType,
        keyword: appliedFilters.keyword || undefined,
        operation_type: appliedFilters.operation_type || undefined,
        result: appliedFilters.result || undefined,
        batch_no: appliedFilters.batch_no || undefined,
        operator_id: appliedFilters.operator_id || undefined,
        created_from: appliedFilters.created_from,
        created_to: appliedFilters.created_to,
      }
      const response = await getOperationHistory(params)
      if (!response.success) {
        throw createServerError(response, t('Failed to load operation history'))
      }
      return response.data ?? EMPTY_HISTORY
    },
    enabled: props.open && Boolean(props.codeType),
  })

  const logs = data?.items ?? EMPTY_HISTORY.items
  const total = data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  const applyFilters = () => {
    setAppliedFilters({
      keyword: keyword.trim(),
      operation_type: operationType,
      result,
      batch_no: batchNo.trim(),
      operator_id: operatorId.trim(),
      created_from: toTimestamp(createdFrom),
      created_to: toTimestamp(createdTo),
    })
    setPage(1)
  }

  const resetFilters = () => {
    setKeyword('')
    setOperationType('')
    setResult('')
    setBatchNo('')
    setOperatorId('')
    setCreatedFrom(undefined)
    setCreatedTo(undefined)
    setAppliedFilters(EMPTY_FILTERS)
    setPage(1)
  }

  const exportCSV = async () => {
    if (!logs.length) {
      toast.error(t('No operation history to export'))
      return
    }
    const headers = [
      'operation_type',
      'result',
      'file_name',
      'batch_no',
      'target_summary',
      'total_count',
      'success_count',
      'failed_count',
      'operator_name',
      'operator_id',
      'created_at',
      'notes',
    ]
    const csvCell = (value: unknown) =>
      `"${String(value ?? '').replaceAll('"', '""')}"`
    const rows = logs.map((item) => {
      const resultKey = getResultKey(item)
      return [
        item.operation_type,
        resultKey,
        item.file_name,
        item.batch_no,
        item.target_summary,
        item.total_count,
        item.success_count,
        item.failed_count,
        item.operator_name || '',
        item.operator_id,
        item.created_at
          ? new Date(item.created_at * 1000).toISOString()
          : '',
        item.notes,
      ]
        .map(csvCell)
        .join(',')
    })
    const fileName = `${props.codeType}-operation-history.csv`
    downloadTextAsFile([headers.join(','), ...rows].join('\n'), fileName)

    const successCount = logs.filter(
      (item) => getResultKey(item) === 'success'
    ).length
    try {
      const logResult = await createOperationHistoryExportLog({
        code_type: props.codeType,
        file_name: fileName,
        batch_no: appliedFilters.batch_no,
        total_count: logs.length,
        success_count: successCount,
        failed_count: logs.length - successCount,
        target_summary: `Exported ${logs.length} operation logs`,
        filters: JSON.stringify(appliedFilters),
        notes: 'Exported from operation history dialog',
      })
      if (!logResult.success) {
        toast.error(
          logResult.message || t('Failed to record export operation log')
        )
        return
      }
      toast.success(t('Operation history exported'))
    } catch (error) {
      toast.error(
        error instanceof Error
          ? error.message
          : t('Failed to record export operation log')
      )
    }
  }

  let listContent: ReactNode
  if (isFetching) {
    listContent = (
      <div className='text-muted-foreground py-8 text-center'>
        {t('Loading...')}
      </div>
    )
  } else if (logs.length === 0) {
    listContent = (
      <div className='text-muted-foreground py-8 text-center'>
        {t('No operation history')}
      </div>
    )
  } else {
    listContent = (
      <div className='space-y-2'>
        {logs.map((log) => {
          const resultKey = getResultKey(log)
          return (
            <div
              key={log.id}
              className='flex items-center justify-between gap-2 rounded-lg border p-3'
            >
              <div className='flex flex-wrap items-center gap-2'>
                <Badge variant={getOperationBadgeVariant(log.operation_type)}>
                  {t(getOperationTypeLabelKey(log.operation_type))}
                </Badge>
                <Badge variant={getResultBadgeVariant(resultKey)}>
                  {t(getResultLabelKey(resultKey))}
                </Badge>
                <span className='text-sm'>
                  {log.success_count}/{log.total_count}
                  {log.failed_count > 0
                    ? ` (${t('Failed')} ${log.failed_count})`
                    : ''}
                </span>
                <span className='text-muted-foreground text-xs'>
                  {log.operator_name
                    ? `${log.operator_name} (#${log.operator_id})`
                    : `#${log.operator_id}`}
                </span>
                <span className='text-muted-foreground text-xs'>
                  {log.created_at
                    ? formatTimestampToDate(log.created_at)
                    : '-'}
                </span>
              </div>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => setDetailRecord(log)}
              >
                {t('Details')}
              </Button>
            </div>
          )
        })}
        {totalPages > 1 ? (
          <div className='flex items-center justify-between pt-2'>
            <span className='text-muted-foreground text-sm'>
              {t('Total')}: {total}
            </span>
            <div className='flex items-center gap-1'>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={page <= 1}
                onClick={() => setPage((current) => Math.max(1, current - 1))}
              >
                {t('Previous')}
              </Button>
              <span className='flex items-center px-2 text-sm'>
                {page} / {totalPages}
              </span>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={page >= totalPages}
                onClick={() =>
                  setPage((current) => Math.min(totalPages, current + 1))
                }
              >
                {t('Next')}
              </Button>
            </div>
          </div>
        ) : null}
      </div>
    )
  }

  let detailContent: ReactNode = null
  if (detailRecord) {
    const resultKey = getResultKey(detailRecord)
    detailContent = (
      <div className='space-y-4'>
        <div className='flex flex-wrap gap-2'>
          <Badge variant={getOperationBadgeVariant(detailRecord.operation_type)}>
            {t(getOperationTypeLabelKey(detailRecord.operation_type))}
          </Badge>
          <Badge variant={getResultBadgeVariant(resultKey)}>
            {t(getResultLabelKey(resultKey))}
          </Badge>
          {detailRecord.batch_no ? (
            <Badge variant='outline'>
              {t('Batch No')}: {detailRecord.batch_no}
            </Badge>
          ) : null}
        </div>

        <div className='grid gap-2 text-sm md:grid-cols-2'>
          <div>
            <strong>{t('File Name')}:</strong>{' '}
            {detailRecord.file_name || '-'}
          </div>
          <div>
            <strong>{t('Target Summary')}:</strong>{' '}
            {detailRecord.target_summary || '-'}
          </div>
          <div>
            <strong>{t('Operator')}:</strong>{' '}
            {detailRecord.operator_name
              ? `${detailRecord.operator_name} (#${detailRecord.operator_id})`
              : `#${detailRecord.operator_id}`}
          </div>
          <div>
            <strong>{t('Time')}:</strong>{' '}
            {detailRecord.created_at
              ? formatTimestampToDate(detailRecord.created_at)
              : '-'}
          </div>
          <div>
            <strong>{t('Total / Success / Failed')}:</strong>{' '}
            {`${detailRecord.total_count} / ${detailRecord.success_count} / ${detailRecord.failed_count}`}
          </div>
          <div>
            <strong>{t('Notes')}:</strong> {detailRecord.notes || '-'}
          </div>
        </div>

        {detailRecord.filters ? (
          <div>
            <Label className='text-sm font-medium'>
              {t('Filter Snapshot')}
            </Label>
            <pre className='bg-muted mt-1 rounded-lg p-3 text-xs break-all whitespace-pre-wrap'>
              {formatDetailText(detailRecord.filters)}
            </pre>
          </div>
        ) : null}

        {detailRecord.error_details ? (
          <div>
            <Label className='text-sm font-medium'>
              {t('Error Details')}
            </Label>
            <pre className='bg-muted mt-1 max-h-64 overflow-auto rounded-lg p-3 text-xs break-all whitespace-pre-wrap'>
              {formatDetailText(detailRecord.error_details)}
            </pre>
          </div>
        ) : null}
      </div>
    )
  }

  return (
    <>
      <Dialog
        open={props.open}
        onOpenChange={props.onOpenChange}
        title={t('Operation History')}
        contentClassName='max-h-[85vh] sm:max-w-4xl'
        footer={
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Close')}
          </Button>
        }
      >
        <div className='space-y-4'>
          <div className='flex flex-wrap items-end gap-2'>
            <div className='w-full space-y-1 md:w-48'>
              <Label className='text-xs'>{t('Keyword')}</Label>
              <Input
                value={keyword}
                onChange={(event) => setKeyword(event.target.value)}
                placeholder={t('File / Summary / Notes')}
              />
            </div>
            <div className='w-full space-y-1 md:w-36'>
              <Label className='text-xs'>{t('Operation Type')}</Label>
              <Select
                value={operationType}
                onValueChange={(value) => setOperationType(value ?? '')}
              >
                <SelectTrigger>
                  <SelectValue placeholder={t('All')} />
                </SelectTrigger>
                <SelectContent>
                  {OPERATION_TYPE_OPTIONS.map((option) => (
                    <SelectItem key={option} value={option}>
                      {t(getOperationTypeLabelKey(option))}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className='w-full space-y-1 md:w-32'>
              <Label className='text-xs'>{t('Result')}</Label>
              <Select
                value={result}
                onValueChange={(value) => setResult(value ?? '')}
              >
                <SelectTrigger>
                  <SelectValue placeholder={t('All')} />
                </SelectTrigger>
                <SelectContent>
                  {RESULT_OPTIONS.map((option) => (
                    <SelectItem key={option} value={option}>
                      {t(getResultLabelKey(option))}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className='w-full space-y-1 md:w-36'>
              <Label className='text-xs'>{t('Batch No')}</Label>
              <Input
                value={batchNo}
                onChange={(event) => setBatchNo(event.target.value)}
                placeholder={t('Batch number')}
              />
            </div>
            <div className='w-full space-y-1 md:w-28'>
              <Label className='text-xs'>{t('Operator ID')}</Label>
              <Input
                value={operatorId}
                onChange={(event) => setOperatorId(event.target.value)}
                placeholder='1'
              />
            </div>
            <div className='w-full space-y-1 md:w-40'>
              <Label className='text-xs'>{t('From')}</Label>
              <DateTimePicker
                value={createdFrom}
                onChange={setCreatedFrom}
                placeholder={t('Start date')}
              />
            </div>
            <div className='w-full space-y-1 md:w-40'>
              <Label className='text-xs'>{t('To')}</Label>
              <DateTimePicker
                value={createdTo}
                onChange={setCreatedTo}
                placeholder={t('End date')}
              />
            </div>
            <div className='flex gap-1'>
              <Button
                type='button'
                size='sm'
                onClick={applyFilters}
                disabled={isFetching}
              >
                {t('Search')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={resetFilters}
              >
                {t('Reset')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={() => {
                  void exportCSV()
                }}
              >
                {t('Export CSV')}
              </Button>
            </div>
          </div>

          {listContent}
        </div>
      </Dialog>

      <Dialog
        open={detailRecord !== null}
        onOpenChange={(open) => {
          if (!open) setDetailRecord(null)
        }}
        title={t('Operation Details')}
        contentClassName='max-h-[85vh] sm:max-w-2xl'
        footer={
          <Button
            type='button'
            variant='outline'
            onClick={() => setDetailRecord(null)}
          >
            {t('Close')}
          </Button>
        }
      >
        {detailContent}
      </Dialog>
    </>
  )
}
