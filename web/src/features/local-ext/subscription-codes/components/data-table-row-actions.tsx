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
import type { Row } from '@tanstack/react-table'
import { Edit, Eye, Power, PowerOff, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DataTableRowActionMenu } from '@/components/data-table'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { updateSubscriptionCodeStatus } from '../api'
import { SUBSCRIPTION_CODE_STATUS, SUCCESS_MESSAGES } from '../constants'
import { isSubscriptionCodeExpired } from '../lib'
import { subscriptionCodeSchema } from '../types'
import { useSubscriptionCodes } from './subscription-codes-provider'

type DataTableRowActionsProps<TData> = {
  row: Row<TData>
}

export function DataTableRowActions<TData>(
  props: DataTableRowActionsProps<TData>
) {
  const { t } = useTranslation()
  const code = subscriptionCodeSchema.parse(props.row.original)
  const { setOpen, setCurrentRow, triggerRefresh } = useSubscriptionCodes()
  const isEnabled = code.status === SUBSCRIPTION_CODE_STATUS.ENABLED
  const isUsed = code.status === SUBSCRIPTION_CODE_STATUS.USED
  const isExpired = isSubscriptionCodeExpired(code.expires_at, code.status)

  const handleToggleStatus = async () => {
    const newStatus = isEnabled
      ? SUBSCRIPTION_CODE_STATUS.DISABLED
      : SUBSCRIPTION_CODE_STATUS.ENABLED
    try {
      const result = await updateSubscriptionCodeStatus(code.id, newStatus)
      if (!result.success) {
        throw createServerError(result, t('Failed to update subscription code'))
      }
      const message = isEnabled
        ? t(SUCCESS_MESSAGES.SUBSCRIPTION_CODE_DISABLED)
        : t(SUCCESS_MESSAGES.SUBSCRIPTION_CODE_ENABLED)
      toast.success(message)
      triggerRefresh()
    } catch (error) {
      handleServerError(error)
    }
  }

  const canEdit = isEnabled && !isExpired
  const canToggle = !isUsed && !isExpired

  return (
    <DataTableRowActionMenu ariaLabel={t('Open menu')} modal={false}>
      <DropdownMenuItem
        onClick={() => {
          setCurrentRow(code)
          setOpen('update')
        }}
        disabled={!canEdit}
      >
        {t('Edit')}
        <DropdownMenuShortcut>
          <Edit size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
      <DropdownMenuItem
        onClick={() => {
          setCurrentRow(code)
          setOpen('usage')
        }}
      >
        {t('View Usage')}
        <DropdownMenuShortcut>
          <Eye size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
      {canToggle ? (
        <DropdownMenuItem
          onClick={() => {
            void handleToggleStatus()
          }}
        >
          {isEnabled ? t('Disable') : t('Enable')}
          <DropdownMenuShortcut>
            {isEnabled ? <PowerOff size={16} /> : <Power size={16} />}
          </DropdownMenuShortcut>
        </DropdownMenuItem>
      ) : null}
      <DropdownMenuSeparator />
      <DropdownMenuItem
        className='text-destructive focus:text-destructive'
        onClick={() => {
          setCurrentRow(code)
          setOpen('delete')
        }}
      >
        {t('Delete')}
        <DropdownMenuShortcut>
          <Trash2 size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
    </DataTableRowActionMenu>
  )
}
