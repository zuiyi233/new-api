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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { deleteRegistrationCode } from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import { useRegistrationCodes } from './registration-codes-provider'

export function RegistrationCodesDeleteDialog() {
  const { t } = useTranslation()
  const { open, setOpen, currentRow, triggerRefresh } = useRegistrationCodes()

  const deletion = useMutation({
    mutationFn: async () => {
      if (!currentRow) return
      const result = await deleteRegistrationCode(currentRow.id)
      if (!result.success) {
        throw createServerError(result, t(ERROR_MESSAGES.DELETE_FAILED))
      }
      return result
    },
    onSuccess: () => {
      toast.success(t(SUCCESS_MESSAGES.REGISTRATION_CODE_DELETED))
      setOpen(null)
      triggerRefresh()
    },
    onError: (error) => {
      handleServerError(error, t(ERROR_MESSAGES.DELETE_FAILED))
    },
  })

  return (
    <ConfirmDialog
      destructive
      open={open === 'delete'}
      onOpenChange={(isOpen) => {
        if (!isOpen && !deletion.isPending) setOpen(null)
      }}
      title={t('Are you sure?')}
      desc={
        <>
          {t('This will permanently delete registration code')}{' '}
          <span className='font-semibold'>{currentRow?.name}</span>
          {t('. This action cannot be undone.')}
        </>
      }
      confirmText={deletion.isPending ? t('Deleting...') : t('Delete')}
      isLoading={deletion.isPending}
      disabled={!currentRow}
      handleConfirm={() => {
        if (currentRow && !deletion.isPending) {
          deletion.mutate()
        }
      }}
    />
  )
}
