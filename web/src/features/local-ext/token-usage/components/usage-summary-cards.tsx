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
import {
  Activity,
  ArrowDownToLine,
  ArrowUpFromLine,
  Coins,
  Layers,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuota } from '@/lib/format'
import { cn } from '@/lib/utils'

import { formatStatNumber } from '../lib/format-stat'
import type { TokenUsageTotals } from '../types'

interface UsageSummaryCardsProps {
  totals: TokenUsageTotals | null
  loading?: boolean
  error?: boolean
}

interface StatValueProps {
  loading?: boolean
  error?: boolean
  formatted: { displayValue: string; fullValue: string }
}

function StatValue(props: StatValueProps) {
  if (props.loading) {
    return (
      <div className='mt-2 flex flex-col gap-1.5'>
        <Skeleton className='h-7 w-20' />
        <Skeleton className='h-3.5 w-28' />
      </div>
    )
  }
  if (props.error) {
    return (
      <div className='text-muted-foreground mt-1.5 font-mono text-lg font-bold tracking-tight tabular-nums sm:mt-2 sm:text-2xl'>
        --
      </div>
    )
  }
  return (
    <div
      className='text-foreground mt-1.5 max-w-full truncate font-mono text-lg font-bold tracking-tight tabular-nums sm:mt-2 sm:text-2xl'
      title={props.formatted.fullValue}
    >
      {props.formatted.displayValue}
    </div>
  )
}

export function UsageSummaryCards(props: UsageSummaryCardsProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const totals = props.totals

  const items = [
    {
      key: 'prompt-tokens',
      title: t('Input Tokens'),
      icon: ArrowDownToLine,
      formatted: formatStatNumber(totals?.prompt_tokens ?? 0, locale),
    },
    {
      key: 'completion-tokens',
      title: t('Output Tokens'),
      icon: ArrowUpFromLine,
      formatted: formatStatNumber(totals?.completion_tokens ?? 0, locale),
    },
    {
      key: 'total-tokens',
      title: t('Total Tokens'),
      icon: Layers,
      formatted: formatStatNumber(totals?.total_tokens ?? 0, locale),
    },
    {
      key: 'requests',
      title: t('Requests'),
      icon: Activity,
      formatted: formatStatNumber(totals?.requests ?? 0, locale),
    },
    {
      key: 'quota',
      title: t('Quota'),
      icon: Coins,
      formatted: {
        displayValue: formatQuota(totals?.quota ?? 0),
        fullValue: formatQuota(totals?.quota ?? 0),
      },
    },
  ]

  return (
    <div className='overflow-hidden rounded-lg border'>
      <div className='divide-border/60 grid min-w-0 grid-cols-2 divide-x sm:grid-cols-3 lg:grid-cols-5'>
        {items.map((item, idx) => {
          const Icon = item.icon
          return (
            <div
              key={item.key}
              role='group'
              aria-label={item.title}
              aria-busy={props.loading}
              className={cn(
                'min-w-0 px-2.5 py-1.5 sm:px-3 sm:py-4 xl:px-4',
                idx === items.length - 1 &&
                  items.length % 2 !== 0 &&
                  'col-span-2 sm:col-span-1'
              )}
            >
              <div className='flex min-w-0 items-center gap-2'>
                <Icon
                  aria-hidden='true'
                  className='text-muted-foreground/60 size-3.5 shrink-0'
                />
                <div
                  className='text-muted-foreground truncate text-xs font-medium tracking-wider uppercase'
                  title={item.title}
                >
                  {item.title}
                </div>
              </div>

              <StatValue
                loading={props.loading}
                error={props.error}
                formatted={item.formatted}
              />
            </div>
          )
        })}
      </div>
    </div>
  )
}
