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
import { useMutation } from '@tanstack/react-query'
import type { Table } from '@tanstack/react-table'
import { FileDown, Power, PowerOff, Trash2 } from 'lucide-react'
import { useState } from 'react'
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
import { createServerError } from '@/lib/server-error-message'

import {
  batchDeleteRegistrationCodes,
  batchUpdateRegistrationCodeStatus,
} from '../api'
import {
  ERROR_MESSAGES,
  REGISTRATION_CODE_STATUS,
  SUCCESS_MESSAGES,
} from '../constants'
import {
  REGISTRATION_CODE_EXPORT_COMMON_COLUMNS,
  buildRegistrationCodeExportColumns,
  type RegistrationCodeExportColumnKey,
} from '../lib'
import type { RegistrationCode } from '../types'
import { ExportColumnsDropdown } from './export-columns-dropdown'
import { useRegistrationCodes } from './registration-codes-provider'

type DataTableBulkActionsProps = {
  table: Table<RegistrationCode>
}

export function DataTableBulkActions(props: DataTableBulkActionsProps) {
  const { t } = useTranslation()
  const { triggerRefresh } = useRegistrationCodes()
  const [exportColumnKeys, setExportColumnKeys] =
    useState<RegistrationCodeExportColumnKey[]>(
      REGISTRATION_CODE_EXPORT_COMMON_COLUMNS
    )
  const [deleteTargets, setDeleteTargets] = useState<
    RegistrationCode[] | null
  >(null)
  const selectedRows = props.table.getFilteredSelectedRowModel().rows
  const selectedIds = selectedRows.map((row) => row.original.id)
  const contentToCopy = selectedRows
    .map((row) => `${row.original.name}\t${row.original.code}`)
    .join('\n')

  const deletion = useMutation({
    mutationFn: async (targets: RegistrationCode[]) => {
      const result = await batchDeleteRegistrationCodes(
        targets.map((item) => item.id)
      )
      if (!result.success) {
        throw createServerError(result, t(ERROR_MESSAGES.BATCH_DELETE_FAILED))
      }
      return result
    },
    onSuccess: (_result, targets) => {
      toast.success(t(SUCCESS_MESSAGES.BATCH_DELETED))
      props.table.setRowSelection((previous) => {
        const next = { ...previous }
        for (const item of targets) delete next[String(item.id)]
        return next
      })
      setDeleteTargets(null)
      triggerRefresh()
    },
    onError: (error) => {
      handleServerError(error, t(ERROR_MESSAGES.BATCH_DELETE_FAILED))
    },
  })

  const handleBatchStatus = async (status: number) => {
    if (selectedIds.length === 0) return
    try {
      const result = await batchUpdateRegistrationCodeStatus(
        selectedIds,
        status
      )
      if (!result.success) {
        throw createServerError(result, t(ERROR_MESSAGES.BATCH_STATUS_FAILED))
      }
      toast.success(t(SUCCESS_MESSAGES.BATCH_STATUS_UPDATED))
      props.table.resetRowSelection()
      triggerRefresh()
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.BATCH_STATUS_FAILED))
    }
  }

  const handleExportSelected = () => {
    const rows = selectedRows.map((row) => row.original)
    if (rows.length === 0) {
      toast.error(t('No registration codes selected'))
      return
    }
    exportRowsToCSV(
      rows,
      buildRegistrationCodeExportColumns(exportColumnKeys),
      'registration-codes-selected.csv'
    )
    toast.success(t('Selected registration codes exported successfully'))
  }

  return (
    <>
      <BulkActionsToolbar table={props.table} entityName={t('registration code')}>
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
                onClick={() => {
                  void handleBatchStatus(REGISTRATION_CODE_STATUS.ENABLED)
                }}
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
                onClick={() => {
                  void handleBatchStatus(REGISTRATION_CODE_STATUS.DISABLED)
                }}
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
                onClick={() =>
                  setDeleteTargets(selectedRows.map((row) => row.original))
                }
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
              />
            }
          >
            <FileDown className='h-4 w-4' />
          </TooltipTrigger>
          <TooltipContent>{t('Export selected')}</TooltipContent>
        </Tooltip>

        <ExportColumnsDropdown
          value={exportColumnKeys}
          onChange={setExportColumnKeys}
        />
      </BulkActionsToolbar>

      <ConfirmDialog
        destructive
        open={deleteTargets !== null}
        onOpenChange={(open) => {
          if (!open && !deletion.isPending) setDeleteTargets(null)
        }}
        title={t('Delete {{count}} registration codes?', {
          count: deleteTargets?.length ?? 0,
        })}
        desc={t('This action cannot be undone.')}
        confirmText={deletion.isPending ? t('Deleting...') : t('Delete')}
        isLoading={deletion.isPending}
        disabled={!deleteTargets?.length}
        handleConfirm={() => {
          if (deleteTargets?.length && !deletion.isPending) {
            deletion.mutate(deleteTargets)
          }
        }}
      />
    </>
  )
}
