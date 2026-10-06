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
import { type Table } from '@tanstack/react-table'
import { Trash2, Power, PowerOff, FileDown, Eraser } from 'lucide-react'
import { Trans, useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { exportRowsToCSV } from '@/lib/download'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { DataTableBulkActions as BulkActionsToolbar } from '@/components/data-table'
import {
  batchDeleteRedemptions,
  batchUpdateRedemptionStatus,
  deleteInvalidRedemptions,
} from '../api'
import { REDEMPTION_STATUS, SUCCESS_MESSAGES } from '../constants'
import { type Redemption } from '../types'
import { useRedemptions } from './redemptions-provider'

const EXPORT_COLUMNS = [
  { key: 'id' as const, label: 'id' },
  { key: 'name' as const, label: 'name' },
  { key: 'key' as const, label: 'key' },
  { key: 'status' as const, label: 'status' },
  { key: 'quota' as const, label: 'quota' },
  { key: 'created_time' as const, label: 'created_time' },
  { key: 'expired_time' as const, label: 'expired_time' },
  { key: 'redeemed_time' as const, label: 'redeemed_time' },
  { key: 'used_user_id' as const, label: 'used_user_id' },
]

type DataTableBulkActionsProps<TData> = {
  table: Table<TData>
}

export function DataTableBulkActions<TData>({
  table,
}: DataTableBulkActionsProps<TData>) {
  const { t } = useTranslation()
  const { triggerRefresh } = useRedemptions()
  const [showDeleteInvalidConfirm, setShowDeleteInvalidConfirm] =
    useState(false)
  const [isDeletingInvalid, setIsDeletingInvalid] = useState(false)
  const selectedRows = table.getFilteredSelectedRowModel().rows

  const selectedIds = useMemo(() => {
    return selectedRows.map((row) => {
      const redemption = row.original as Redemption
      return redemption.id
    })
  }, [selectedRows])

  const contentToCopy = useMemo(() => {
    const selectedCodes = selectedRows.map((row) => {
      const redemption = row.original as Redemption
      return `${redemption.name}\t${redemption.key}`
    })
    return selectedCodes.join('\n')
  }, [selectedRows])

  const handleBatchEnable = async () => {
    if (selectedIds.length === 0) return
    const result = await batchUpdateRedemptionStatus(
      selectedIds,
      REDEMPTION_STATUS.ENABLED
    )
    if (result.success) {
      toast.success(t(SUCCESS_MESSAGES.BATCH_STATUS_UPDATED))
      table.resetRowSelection()
      triggerRefresh()
    }
  }

  const handleBatchDisable = async () => {
    if (selectedIds.length === 0) return
    const result = await batchUpdateRedemptionStatus(
      selectedIds,
      REDEMPTION_STATUS.DISABLED
    )
    if (result.success) {
      toast.success(t(SUCCESS_MESSAGES.BATCH_STATUS_UPDATED))
      table.resetRowSelection()
      triggerRefresh()
    }
  }

  const handleBatchDelete = async () => {
    if (selectedIds.length === 0) return
    const result = await batchDeleteRedemptions(selectedIds)
    if (result.success) {
      toast.success(t(SUCCESS_MESSAGES.BATCH_DELETED))
      table.resetRowSelection()
      triggerRefresh()
    }
  }

  const handleExportSelected = () => {
    const rows = selectedRows.map((row) => row.original as Redemption)
    if (rows.length === 0) {
      toast.error(t('No redemption codes selected'))
      return
    }
    exportRowsToCSV(rows, EXPORT_COLUMNS, 'redemption-codes-selected.csv')
    toast.success(t('Selected redemption codes exported successfully'))
  }

  const handleDeleteInvalid = async () => {
    setIsDeletingInvalid(true)
    try {
      const result = await deleteInvalidRedemptions()

      if (result.success) {
        const count = result.data || 0
        toast.success(
          t('Successfully deleted {{count}} invalid redemption codes', {
            count,
          })
        )
        table.resetRowSelection()
        triggerRefresh()
        setShowDeleteInvalidConfirm(false)
      }
    } finally {
      setIsDeletingInvalid(false)
    }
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
                variant='outline'
                size='icon'
                className='size-8'
                onClick={handleBatchEnable}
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
                variant='outline'
                size='icon'
                className='size-8'
                onClick={handleBatchDisable}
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
                variant='destructive'
                size='icon'
                className='size-8'
                onClick={handleBatchDelete}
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
                variant='outline'
                size='icon'
                className='size-8'
                onClick={handleExportSelected}
              />
            }
          >
            <FileDown className='h-4 w-4' />
          </TooltipTrigger>
          <TooltipContent>{t('Export selected')}</TooltipContent>
        </Tooltip>

        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant='destructive'
                size='icon'
                onClick={() => setShowDeleteInvalidConfirm(true)}
                className='size-8'
                aria-label={t('Delete invalid redemption codes')}
                title={t('Delete invalid redemption codes')}
              />
            }
          >
            <Eraser className='h-4 w-4' />
            <span className='sr-only'>{t('Delete invalid codes')}</span>
          </TooltipTrigger>
          <TooltipContent>
            <p>{t('Delete invalid codes (used/disabled/expired)')}</p>
          </TooltipContent>
        </Tooltip>
      </BulkActionsToolbar>

      <ConfirmDialog
        destructive
        open={showDeleteInvalidConfirm}
        onOpenChange={setShowDeleteInvalidConfirm}
        handleConfirm={handleDeleteInvalid}
        isLoading={isDeletingInvalid}
        className='max-w-md'
        title={t('Delete Invalid Redemption Codes?')}
        desc={
          <>
            <Trans
              t={t}
              i18nKey='This will delete all <strong>used</strong>, <strong>disabled</strong>, and <strong>expired</strong> redemption codes.'
              components={{ strong: <strong /> }}
            />
            <br />
            {t('This action cannot be undone.')}
          </>
        }
        confirmText={t('Delete Invalid')}
      />
    </>
  )
}
