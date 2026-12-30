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
import type { TFunction } from 'i18next'

import { formatTimestampToDate } from '@/lib/format'

import type { RedeemCodeResult } from './types'

export interface RedeemResultDisplay {
  title: string
  description?: string
}

function concurrencyModeLabel(mode: string, t: TFunction): string {
  if (mode === 'override') return t('Concurrency Override')
  return t('Concurrency Stack')
}

export function buildRedeemResultDisplay(
  result: RedeemCodeResult,
  t: TFunction,
  formatQuota: (quota: number) => string
): RedeemResultDisplay {
  const quota = result.quota ?? 0
  const details: string[] = []
  let title = t('Redemption successful')

  switch (result.action) {
    case 'quota_topup':
      title = t('Redemption successful! Added: {{quota}}', {
        quota: formatQuota(quota),
      })
      if (quota > 0) details.push(t('Quota credited: {{quota}}', { quota: formatQuota(quota) }))
      break
    case 'quota_and_concurrency':
      title = t('Redemption successful! Added: {{quota}} and concurrency benefit active', {
        quota: formatQuota(quota),
      })
      if (quota > 0) details.push(t('Quota credited: {{quota}}', { quota: formatQuota(quota) }))
      break
    case 'grant_concurrency':
      title = t('Redemption successful! Concurrency benefit active')
      break
    case 'grant_makeup_card':
      title = t('Redemption successful! Makeup cards credited: {{count}}', {
        count: result.makeup_cards ?? 0,
      })
      details.push(t('Makeup cards credited: {{count}}', { count: result.makeup_cards ?? 0 }))
      break
    case 'create_subscription':
      title = t('Redemption successful! Subscription activated: {{plan}}', {
        plan: result.subscription?.plan_title ?? '-',
      })
      if (result.subscription?.end_time) {
        details.push(
          t('Subscription expires: {{time}}', {
            time: formatTimestampToDate(result.subscription.end_time),
          })
        )
      }
      break
    default:
      if (quota > 0) details.push(t('Quota credited: {{quota}}', { quota: formatQuota(quota) }))
      break
  }

  if (result.concurrency) {
    const mode = concurrencyModeLabel(result.concurrency.mode, t)
    details.push(
      t('Concurrency: {{mode}} {{value}}', {
        mode,
        value: result.concurrency.value,
      })
    )
    if ((result.concurrency.effective_limit ?? 0) > 0) {
      details.push(
        t('Effective concurrency limit: {{limit}}', {
          limit: result.concurrency.effective_limit,
        })
      )
    }
    if ((result.concurrency.expires_at ?? 0) > 0) {
      details.push(
        t('Expires: {{time}}', {
          time: formatTimestampToDate(result.concurrency.expires_at),
        })
      )
    } else {
      details.push(t('Never expires'))
    }
  }

  return {
    title,
    description: details.length > 0 ? details.join('\n') : undefined,
  }
}
