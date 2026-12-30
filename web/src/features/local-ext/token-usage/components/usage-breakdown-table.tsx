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
import { Boxes, Radio, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { TitledCard } from '@/components/ui/titled-card'
import { toIntlLocale } from '@/i18n/languages'
import { formatPercent, formatQuota } from '@/lib/format'

import { formatStatNumber } from '../lib/format-stat'
import type { TokenUsageBreakdownRow } from '../types'

interface UsageBreakdownTableProps {
  kind: 'channel' | 'model'
  rows: TokenUsageBreakdownRow[]
  loading?: boolean
  /** Currently drilled-down row key (String(channel_id) or model_name). */
  activeKey?: string | null
  onToggleRow: (key: string) => void
}

const SKELETON_ROW_KEYS = ['row-1', 'row-2', 'row-3', 'row-4', 'row-5'] as const
const SKELETON_CELL_KEYS = [
  'cell-1',
  'cell-2',
  'cell-3',
  'cell-4',
  'cell-5',
  'cell-6',
  'cell-7',
] as const

export function UsageBreakdownTable(props: UsageBreakdownTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const nameHeader = props.kind === 'channel' ? t('Channel') : t('Model')
  const Icon = props.kind === 'channel' ? Radio : Boxes
  const activeRow = props.activeKey
    ? props.rows.find((row) => row.key === props.activeKey)
    : undefined

  const rowsTotal = props.rows.reduce(
    (sum, row) => sum + (Number(row.total_tokens) || 0),
    0
  )

  return (
    <TitledCard
      title={
        props.kind === 'channel' ? t('Channel Breakdown') : t('Model Breakdown')
      }
      icon={
        <Icon aria-hidden='true' className='text-muted-foreground size-4' />
      }
      disableHoverEffect
      action={
        props.activeKey && activeRow ? (
          <Badge variant='secondary' className='gap-1 py-1 pr-1 pl-2.5'>
            <span className='max-w-40 truncate'>{activeRow.name}</span>
            <button
              type='button'
              aria-label={t('Clear')}
              className='hover:bg-muted focus-visible:ring-ring/50 flex size-5 items-center justify-center rounded-sm outline-none focus-visible:ring-2'
              onClick={() => props.onToggleRow(props.activeKey ?? '')}
            >
              <X className='size-3.5' aria-hidden='true' />
            </button>
          </Badge>
        ) : undefined
      }
      contentClassName='p-0 sm:p-0'
    >
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{nameHeader}</TableHead>
            <TableHead className='text-right'>{t('Request Count')}</TableHead>
            <TableHead className='text-right'>{t('Input Tokens')}</TableHead>
            <TableHead className='text-right'>{t('Output Tokens')}</TableHead>
            <TableHead className='text-right'>{t('Total Tokens')}</TableHead>
            <TableHead className='w-40'>{t('Share')}</TableHead>
            <TableHead className='text-right'>{t('Quota')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.loading &&
            SKELETON_ROW_KEYS.map((rowKey) => (
              <TableRow key={rowKey}>
                {SKELETON_CELL_KEYS.map((cellKey) => (
                  <TableCell key={cellKey}>
                    <Skeleton className='h-5 w-full' />
                  </TableCell>
                ))}
              </TableRow>
            ))}
          {!props.loading && props.rows.length === 0 && (
            <TableRow>
              <TableCell
                colSpan={7}
                className='text-muted-foreground h-24 text-center'
              >
                {t('No data')}
              </TableCell>
            </TableRow>
          )}
          {!props.loading &&
            props.rows.length > 0 &&
            props.rows.map((row) => {
              const share =
                rowsTotal > 0
                  ? ((Number(row.total_tokens) || 0) / rowsTotal) * 100
                  : 0
              const requests = formatStatNumber(
                Number(row.requests) || 0,
                locale
              )
              const promptTokens = formatStatNumber(
                Number(row.prompt_tokens) || 0,
                locale
              )
              const completionTokens = formatStatNumber(
                Number(row.completion_tokens) || 0,
                locale
              )
              const totalTokens = formatStatNumber(
                Number(row.total_tokens) || 0,
                locale
              )
              const isActive = props.activeKey === row.key

              return (
                <TableRow
                  key={row.key}
                  data-state={isActive ? 'selected' : undefined}
                  className='cursor-pointer'
                  onClick={() => props.onToggleRow(row.key)}
                >
                  <TableCell>
                    <button
                      type='button'
                      aria-pressed={isActive}
                      className='focus-visible:ring-ring/50 max-w-60 truncate rounded-sm text-left font-medium outline-none hover:underline focus-visible:ring-2'
                      onClick={(event) => {
                        event.stopPropagation()
                        props.onToggleRow(row.key)
                      }}
                    >
                      {row.name}
                    </button>
                  </TableCell>
                  <TableCell className='text-right' title={requests.fullValue}>
                    {requests.displayValue}
                  </TableCell>
                  <TableCell
                    className='text-right'
                    title={promptTokens.fullValue}
                  >
                    {promptTokens.displayValue}
                  </TableCell>
                  <TableCell
                    className='text-right'
                    title={completionTokens.fullValue}
                  >
                    {completionTokens.displayValue}
                  </TableCell>
                  <TableCell
                    className='text-right'
                    title={totalTokens.fullValue}
                  >
                    {totalTokens.displayValue}
                  </TableCell>
                  <TableCell>
                    <div className='flex items-center gap-2'>
                      <div
                        className='bg-muted h-1.5 min-w-16 flex-1 rounded-full'
                        role='presentation'
                      >
                        <div
                          className='bg-primary h-full rounded-full'
                          style={{
                            width: `${Math.min(100, Math.max(0, share))}%`,
                          }}
                        />
                      </div>
                      <span className='text-muted-foreground w-14 shrink-0 text-right text-xs tabular-nums'>
                        {formatPercent(share)}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className='text-right'>
                    {formatQuota(Number(row.quota) || 0)}
                  </TableCell>
                </TableRow>
              )
            })}
        </TableBody>
      </Table>
    </TitledCard>
  )
}
