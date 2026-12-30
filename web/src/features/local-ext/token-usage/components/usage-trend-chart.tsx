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
import { VChart } from '@visactor/react-vchart'
import { BarChart3 } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { TitledCard } from '@/components/ui/titled-card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatQuota } from '@/lib/format'
import { useChartTheme } from '@/lib/use-chart-theme'
import { VCHART_OPTION } from '@/lib/vchart'

import { formatBucketLabel } from '../lib/time-range'
import type { TokenUsageGranularity, TokenUsageSeriesPoint } from '../types'

// Mirrors the chart-spec alias used by features/dashboard/types.ts: VChart
// specs are built as plain objects with callback hooks, which the typed
// IChartSpec union cannot express directly.
type VChartSpec = Record<string, unknown>

interface TrendDatum {
  Time: string
  Type: string
  Tokens: number
  Requests: number
  Quota: number
}

interface TooltipLineItem {
  key: string
  value: string | number
  datum?: Record<string, unknown>
}

interface UsageTrendChartProps {
  series: TokenUsageSeriesPoint[]
  granularity: TokenUsageGranularity
  loading?: boolean
  error?: boolean
}

const CHART_COLOR_VARIABLES = ['--chart-1', '--chart-2'] as const

function getThemeChartColors(): string[] {
  if (typeof document === 'undefined') return []
  const rootStyle = window.getComputedStyle(document.documentElement)
  const bodyStyle = window.getComputedStyle(document.body)

  return CHART_COLOR_VARIABLES.map((name) => {
    return (
      bodyStyle.getPropertyValue(name) || rootStyle.getPropertyValue(name)
    ).trim()
  }).filter(Boolean)
}

export function UsageTrendChart(props: UsageTrendChartProps) {
  const { t, i18n } = useTranslation()
  const { resolvedTheme, themeReady } = useChartTheme()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const chartValues = useMemo(() => {
    if (props.loading) return []
    const inputLabel = t('Input Tokens')
    const outputLabel = t('Output Tokens')
    const values: TrendDatum[] = []

    for (const point of props.series) {
      const time = formatBucketLabel(point.bucket, props.granularity)
      values.push({
        Time: time,
        Type: inputLabel,
        Tokens: point.prompt_tokens,
        Requests: point.requests,
        Quota: point.quota,
      })
      values.push({
        Time: time,
        Type: outputLabel,
        Tokens: point.completion_tokens,
        Requests: point.requests,
        Quota: point.quota,
      })
    }

    return values
  }, [props.series, props.loading, props.granularity, t])

  const spec = useMemo<VChartSpec | null>(() => {
    if (chartValues.length === 0) return null

    const colors = getThemeChartColors()
    const numberFormat = (value: number) => formatNumber(value, locale)

    return {
      type: 'bar',
      data: [{ id: 'tokenUsageData', values: chartValues }],
      xField: 'Time',
      yField: 'Tokens',
      seriesField: 'Type',
      stack: true,
      legends: { visible: true },
      color: colors.length >= 2 ? colors : undefined,
      axes: [{ orient: 'bottom', label: { autoHide: true } }],
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) =>
                String(datum?.Type ?? ''),
              value: (datum: Record<string, unknown>) =>
                numberFormat(Number(datum?.Tokens) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) =>
                String(datum?.Type ?? ''),
              value: (datum: Record<string, unknown>) =>
                Number(datum?.Tokens) || 0,
            },
          ],
          updateContent: (array: TooltipLineItem[]) => {
            let totalTokens = 0
            let requests = 0
            let quota = 0

            for (const item of array) {
              const datum = (item.datum ?? {}) as Partial<TrendDatum>
              totalTokens += Number(datum.Tokens) || 0
              requests += Number(datum.Requests) || 0
              quota += Number(datum.Quota) || 0
              item.value = numberFormat(Number(item.value) || 0)
            }

            array.unshift({
              key: t('Total'),
              value: numberFormat(totalTokens),
            })
            array.push({ key: t('Requests'), value: numberFormat(requests) })
            array.push({ key: t('Quota'), value: formatQuota(quota) })
            return array
          },
        },
      },
      background: { fill: 'transparent' },
      animation: true,
    }
  }, [chartValues, locale, t])

  const chartKey = [
    props.granularity,
    props.loading ? 'loading' : 'ready',
    props.series.length,
    resolvedTheme,
  ].join('-')

  return (
    <TitledCard
      title={t('Usage Trend')}
      icon={
        <BarChart3
          aria-hidden='true'
          className='text-muted-foreground size-4'
        />
      }
      disableHoverEffect
    >
      {props.loading && <Skeleton className='h-[300px] w-full sm:h-96' />}
      {!props.loading && props.error && (
        <div className='text-muted-foreground flex h-[300px] items-center justify-center text-sm sm:h-96'>
          {t('Failed to load data')}
        </div>
      )}
      {!props.loading &&
        !props.error &&
        (chartValues.length === 0 || !spec) && (
          <div className='text-muted-foreground flex h-[300px] items-center justify-center text-sm sm:h-96'>
            {t('No data')}
          </div>
        )}
      {!props.loading && !props.error && chartValues.length > 0 && spec && (
        <div className='h-[300px] sm:h-96'>
          {themeReady && (
            <VChart
              key={chartKey}
              spec={{
                ...spec,
                theme: resolvedTheme === 'dark' ? 'dark' : 'light',
                background: 'transparent',
              }}
              option={VCHART_OPTION}
            />
          )}
        </div>
      )}
    </TitledCard>
  )
}
