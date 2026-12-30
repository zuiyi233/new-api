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
import { AlertTriangle, RotateCcw } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { ROLE } from '@/lib/roles'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getTokenUsage } from './api'
import { UsageBreakdownTable } from './components/usage-breakdown-table'
import { UsageFilters } from './components/usage-filters'
import { UsageSummaryCards } from './components/usage-summary-cards'
import { UsageTrendChart } from './components/usage-trend-chart'
import {
  buildUsageTimeRange,
  getTzOffset,
  type UsageTimeRangePreset,
} from './lib/time-range'
import type { TokenUsageBreakdownRow, TokenUsageGranularity } from './types'

export function TokenUsage() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const isAdmin = Boolean(user?.role && user.role >= ROLE.ADMIN)

  const [preset, setPreset] = useState<UsageTimeRangePreset>('today')
  const [granularity, setGranularity] = useState<TokenUsageGranularity>('hour')
  const [customStart, setCustomStart] = useState<Date | undefined>(undefined)
  const [customEnd, setCustomEnd] = useState<Date | undefined>(undefined)
  const [channelFilter, setChannelFilter] = useState<number | null>(null)
  const [modelFilter, setModelFilter] = useState<string | null>(null)

  const range = useMemo(
    () => buildUsageTimeRange(preset, customStart, customEnd),
    [preset, customStart, customEnd]
  )

  const query = useQuery({
    queryKey: [
      'token-usage',
      range?.start_timestamp,
      range?.end_timestamp,
      granularity,
      isAdmin,
      channelFilter,
      modelFilter,
    ],
    queryFn: async () => {
      if (!range) {
        throw createServerError(
          { message: t('Failed to load data') },
          t('Failed to load data')
        )
      }
      const res = await getTokenUsage(
        {
          start_timestamp: range.start_timestamp,
          end_timestamp: range.end_timestamp,
          granularity,
          tz_offset: getTzOffset(),
          ...(isAdmin && channelFilter != null
            ? { channel: channelFilter }
            : {}),
          ...(modelFilter ? { model_name: modelFilter } : {}),
        },
        isAdmin
      )
      // The server validates the range/granularity combination and names the
      // reason (for example the hour-granularity cap), so surface its message
      // instead of a generic failure.
      if (res?.success && res.data) {
        return res.data
      }
      throw createServerError(res, t('Failed to load data'))
    },
    enabled: range !== null,
    retry: false,
    meta: { errorToast: false },
  })

  const data = query.data ?? null
  const loading = !range || query.isPending || query.isFetching
  const error = query.isError
    ? getServerErrorMessage(query.error, t('Failed to load data'))
    : null

  const handlePresetChange = useCallback((next: UsageTimeRangePreset) => {
    setPreset(next)
  }, [])

  const handleGranularityChange = useCallback((next: TokenUsageGranularity) => {
    setGranularity(next)
  }, [])

  const handleCustomStartChange = useCallback((date?: Date) => {
    setCustomStart(date)
    setPreset('custom')
  }, [])

  const handleCustomEndChange = useCallback((date?: Date) => {
    setCustomEnd(date)
    setPreset('custom')
  }, [])

  const handleChannelToggle = useCallback((key: string) => {
    // Rows with channel_id=0 (logs not attributed to a channel) would send
    // channel=0, which the backend ignores; the filter state and data would
    // diverge, so do not drill down from them.
    if (key === '0') return
    setChannelFilter((prev) => (prev === Number(key) ? null : Number(key)))
  }, [])

  const handleModelToggle = useCallback((key: string) => {
    setModelFilter((prev) => (prev === key ? null : key))
  }, [])

  const handleRetry = useCallback(() => {
    void query.refetch()
  }, [query])

  const channelRows = useMemo<TokenUsageBreakdownRow[]>(
    () =>
      (data?.channels ?? []).map((row) => ({
        key: String(row.channel_id),
        // channel_id=0 means the log was written without an attributed
        // channel; the backend leaves channel_name empty for it on purpose.
        name:
          row.channel_id === 0
            ? t('Unknown')
            : row.channel_name || String(row.channel_id),
        prompt_tokens: row.prompt_tokens,
        completion_tokens: row.completion_tokens,
        total_tokens: row.total_tokens,
        requests: row.requests,
        quota: row.quota,
      })),
    [data, t]
  )

  const modelRows = useMemo<TokenUsageBreakdownRow[]>(
    () =>
      (data?.models ?? []).map((row) => ({
        key: row.model_name,
        name: row.model_name,
        prompt_tokens: row.prompt_tokens,
        completion_tokens: row.completion_tokens,
        total_tokens: row.total_tokens,
        requests: row.requests,
        quota: row.quota,
      })),
    [data]
  )

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Token Usage')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-4'>
          <UsageFilters
            preset={preset}
            granularity={granularity}
            customStart={customStart}
            customEnd={customEnd}
            onPresetChange={handlePresetChange}
            onGranularityChange={handleGranularityChange}
            onCustomStartChange={handleCustomStartChange}
            onCustomEndChange={handleCustomEndChange}
          />

          {error !== null && (
            <div
              role='alert'
              className='border-destructive/40 bg-destructive/10 flex items-center justify-between gap-3 rounded-lg border px-4 py-3 text-sm'
            >
              <div className='text-destructive flex items-center gap-2'>
                <AlertTriangle className='size-4' aria-hidden='true' />
                <span>{error}</span>
              </div>
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={handleRetry}
              >
                <RotateCcw className='mr-2 size-3.5' aria-hidden='true' />
                {t('Retry')}
              </Button>
            </div>
          )}

          <UsageSummaryCards
            totals={data?.totals ?? null}
            loading={loading}
            error={error !== null}
          />

          <UsageTrendChart
            series={data?.series ?? []}
            granularity={data?.granularity ?? granularity}
            loading={loading}
            error={error !== null}
          />

          {/* The channel section is admin-only: the self endpoint returns no
              channel breakdown, so render it only when the response has one. */}
          {channelRows.length > 0 && (
            <UsageBreakdownTable
              kind='channel'
              rows={channelRows}
              loading={loading}
              activeKey={channelFilter != null ? String(channelFilter) : null}
              onToggleRow={handleChannelToggle}
            />
          )}

          <UsageBreakdownTable
            kind='model'
            rows={modelRows}
            loading={loading}
            activeKey={modelFilter}
            onToggleRow={handleModelToggle}
          />
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
