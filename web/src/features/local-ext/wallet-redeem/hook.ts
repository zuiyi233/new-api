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
import { useQueryClient } from '@tanstack/react-query'
import i18next from 'i18next'
import { useCallback, useState } from 'react'
import { toast } from 'sonner'

import { getSelf } from '@/lib/api'
import { formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { redeemUnifiedCode } from './api'
import { buildRedeemResultDisplay } from './result'

export function invalidateWalletRedeemQueries(
  queryClient: ReturnType<typeof useQueryClient>
) {
  for (const queryKey of [
    ['ext-concurrency-snapshot'],
    ['concurrency-snapshot'],
    ['user-self'],
    ['self'],
  ]) {
    void queryClient.invalidateQueries({ queryKey })
  }
}

export function useUnifiedRedemption() {
  const [redeeming, setRedeeming] = useState(false)
  const queryClient = useQueryClient()

  const redeemCode = useCallback(
    async (code: string): Promise<boolean> => {
      if (!code || code.trim() === '') {
        toast.error(i18next.t('Please enter a redemption code'))
        return false
      }

      try {
        setRedeeming(true)
        const response = await redeemUnifiedCode(code.trim())

        if (response.success && response.data) {
          const display = buildRedeemResultDisplay(
            response.data,
            i18next.t,
            formatQuota
          )
          toast.success(
            display.title,
            display.description ? { description: display.description } : undefined
          )
          invalidateWalletRedeemQueries(queryClient)
          await getSelf()
          return true
        }

        handleServerError(response, i18next.t('Redemption failed'))
        return false
      } catch (error) {
        handleServerError(error, i18next.t('Redemption failed'))
        return false
      } finally {
        setRedeeming(false)
      }
    },
    [queryClient]
  )

  return {
    redeeming,
    redeemCode,
  }
}
