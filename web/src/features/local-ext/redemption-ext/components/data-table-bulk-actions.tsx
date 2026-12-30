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
import type { Table } from '@tanstack/react-table'
import { FileDown, Power, PowerOff, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { DataTableBulkActions as BulkActionsToolbar } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { exportRowsToCSV } from '@/features/local-ext/common/lib/download'
import { handleServerError } from '@/lib/handle-server-error'

import { batchDeleteRedemptions, batchUpdateRedemptionStatus } from '../api'
import {
  ERROR_MESSAGES,
  REDEMPTION_STATUS,
  SUCCESS_MESSAGES,
} from '../constants'
import type { Redemption } from '../types'
import { useRedemptions } from './redemptions-provider'

const EXPORT_COLUMNS: { key: keyof Redemption; label: string }[] = [
  { key: 'id', label: 'id' },
  { key: 'name', label: 'name' },
  { key: 'key', label: 'key' },
  { key: 'status', label: 'status' },
  { key: 'quota', label: 'quota' },
  { key: 'created_time', label: 'created_time' },
  { key: 'expired_time', label: 'expired_time' },
  { key: 'redeemed_time', label: 'redeemed_time' },
  { key: 'used_user_id', label: 'used_user_id' },
  { key: 'benefit_type', label: 'benefit_type' },
  { key: 'concurrency_mode', label: 'concurrency_mode' },
  { key: 'concurrency_value', label: 'concurrency_value' },
  { key: 'benefit_expires_at', label: 'benefit_expires_at' },
  { key: 'batch_no', label: 'batch_no' },
  { key: 'campaign_name', label: 'campaign_name' },
  { key: 'channel', label: 'channel' },
  { key: 'source_platform', label: 'source_platform' },
  { key: 'external_order_no', label: 'external_order_no' },
  { key: 'notes', label: 'notes' },
]

type DataTableBulkActionsProps = {
  table: Table<Redemption>
}

export function DataTableBulkActions({ table }: DataTableBulkActionsProps) {
  const { t } = useTranslation()
  const { triggerRefresh } = useRedemptions()
  const [deleteTargets, setDeleteTargets] = useState<Redemption[] | null>(null)
  const [isUpdating, setIsUpdating] = useState(false)
  const [isDeleting, setIsDeleting] = useState(false)
  const selectedRows = table.getFilteredSelectedRowModel().rows

  const selectedIds = useMemo(
    () => selectedRows.map((row) => row.original.id),
    [selectedRows]
  )

  const contentToCopy = useMemo(
    () =>
      selectedRows
        .map((row) => `${row.original.name}\t${row.original.key}`)
        .join('\n'),
    [selectedRows]
  )

  const handleBatchStatus = async (status: number) => {
    if (selectedIds.length === 0) return
    setIsUpdating(true)
    try {
      const result = await batchUpdateRedemptionStatus(selectedIds, status)
      if (!result.success) {
        handleServerError(result, t(ERROR_MESSAGES.BATCH_STATUS_FAILED))
        return
      }
      toast.success(t(SUCCESS_MESSAGES.BATCH_STATUS_UPDATED))
      table.resetRowSelection()
      triggerRefresh()
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.BATCH_STATUS_FAILED))
    } finally {
      setIsUpdating(false)
    }
  }

  const handleBatchDelete = async () => {
    if (!deleteTargets?.length) return
    setIsDeleting(true)
    try {
      const result = await batchDeleteRedemptions(
        deleteTargets.map((code) => code.id)
      )
      if (!result.success) {
        handleServerError(result, t(ERROR_MESSAGES.BATCH_DELETE_FAILED))
        return
      }
      toast.success(t(SUCCESS_MESSAGES.BATCH_DELETED))
      table.resetRowSelection()
      setDeleteTargets(null)
      triggerRefresh()
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.BATCH_DELETE_FAILED))
    } finally {
      setIsDeleting(false)
    }
  }

  const handleExportSelected = () => {
    const rows = selectedRows.map((row) => row.original)
    if (rows.length === 0) {
      toast.error(t('No redemption codes selected'))
      return
    }
    exportRowsToCSV(rows, EXPORT_COLUMNS, 'redemption-codes-selected.csv')
    toast.success(t('Selected redemption codes exported successfully'))
  }

  return (
    <>
      <BulkActionsToolbar table={table} entityName={t('redemption code')}>
        <CopyButton
          value={contentToCopy}
          variant='outline'
          size='icon'
          className='size-8'
          tooltip={t('Copy selected codes')}
          successTooltip={t('Codes copied!')}
          aria-label={t('Copy selected codes')}
        />

        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type='button'
                variant='outline'
                size='icon'
                className='size-8'
                disabled={isUpdating}
                onClick={() => handleBatchStatus(REDEMPTION_STATUS.ENABLED)}
                aria-label={t('Enable selected')}
              />
            }
          >
            <Power className='h-4 w-4' />
          </TooltipTrigger>
          <TooltipContent>{t('Enable selected')}</TooltipContent>
        </Tooltip>

        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type='button'
                variant='outline'
                size='icon'
                className='size-8'
                disabled={isUpdating}
                onClick={() => handleBatchStatus(REDEMPTION_STATUS.DISABLED)}
                aria-label={t('Disable selected')}
              />
            }
          >
            <PowerOff className='h-4 w-4' />
          </TooltipTrigger>
          <TooltipContent>{t('Disable selected')}</TooltipContent>
        </Tooltip>

        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type='button'
                variant='destructive'
                size='icon'
                className='size-8'
                disabled={isDeleting}
                onClick={() => setDeleteTargets(selectedRows.map((row) => row.original))}
                aria-label={t('Delete selected')}
              />
            }
          >
            <Trash2 className='h-4 w-4' />
          </TooltipTrigger>
          <TooltipContent>{t('Delete selected')}</TooltipContent>
        </Tooltip>

        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type='button'
                variant='outline'
                size='icon'
                className='size-8'
                onClick={handleExportSelected}
                aria-label={t('Export selected')}
              />
            }
          >
            <FileDown className='h-4 w-4' />
          </TooltipTrigger>
          <TooltipContent>{t('Export selected')}</TooltipContent>
        </Tooltip>
      </BulkActionsToolbar>

      <ConfirmDialog
        destructive
        open={deleteTargets !== null}
        onOpenChange={(isOpen) => {
          if (!isOpen && !isDeleting) setDeleteTargets(null)
        }}
        title={t('Delete {{count}} redemption codes?', {
          count: deleteTargets?.length ?? 0,
        })}
        desc={t('This action cannot be undone.')}
        confirmText={isDeleting ? t('Deleting...') : t('Delete')}
        isLoading={isDeleting}
        disabled={!deleteTargets?.length}
        handleConfirm={handleBatchDelete}
      />
    </>
  )
}
