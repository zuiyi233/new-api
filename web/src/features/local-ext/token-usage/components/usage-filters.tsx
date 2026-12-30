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
import { Calendar } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { DateTimePicker } from '@/components/datetime-picker'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import {
  USAGE_GRANULARITY_OPTIONS,
  USAGE_TIME_RANGE_PRESETS,
  type UsageTimeRangePreset,
} from '../lib/time-range'
import type { TokenUsageGranularity } from '../types'

interface UsageFiltersProps {
  preset: UsageTimeRangePreset
  granularity: TokenUsageGranularity
  customStart?: Date
  customEnd?: Date
  disabled?: boolean
  onPresetChange: (preset: UsageTimeRangePreset) => void
  onGranularityChange: (granularity: TokenUsageGranularity) => void
  onCustomStartChange: (date?: Date) => void
  onCustomEndChange: (date?: Date) => void
}

export function UsageFilters(props: UsageFiltersProps) {
  const { t } = useTranslation()

  return (
    <div className='overflow-hidden rounded-lg border'>
      <div className='flex flex-col gap-3 p-3 sm:p-4'>
        <div className='flex flex-wrap items-center gap-x-3 gap-y-2'>
          <div className='flex items-center gap-2 text-sm font-medium'>
            <Calendar
              className='text-muted-foreground/60 size-4'
              aria-hidden='true'
            />
            {t('Quick Range')}
          </div>
          <div className='flex flex-wrap gap-2' role='group'>
            {USAGE_TIME_RANGE_PRESETS.map((preset) => (
              <Button
                key={preset.value}
                type='button'
                size='sm'
                variant={props.preset === preset.value ? 'default' : 'outline'}
                disabled={props.disabled}
                aria-pressed={props.preset === preset.value}
                onClick={() => props.onPresetChange(preset.value)}
              >
                {t(preset.labelKey)}
              </Button>
            ))}
          </div>
        </div>

        <div className='flex flex-wrap items-end gap-3'>
          <div
            className='grid gap-1.5'
            role='group'
            aria-labelledby='token-usage-start-label'
          >
            <Label id='token-usage-start-label'>{t('Start Time')}</Label>
            <DateTimePicker
              value={props.customStart}
              onChange={props.onCustomStartChange}
              placeholder={t('Select start time')}
            />
          </div>

          <div
            className='grid gap-1.5'
            role='group'
            aria-labelledby='token-usage-end-label'
          >
            <Label id='token-usage-end-label'>{t('End Time')}</Label>
            <DateTimePicker
              value={props.customEnd}
              onChange={props.onCustomEndChange}
              placeholder={t('Select end time')}
            />
          </div>

          <div className='grid gap-1.5'>
            <Label htmlFor='token-usage-granularity'>
              {t('Time Granularity')}
            </Label>
            <Select
              items={USAGE_GRANULARITY_OPTIONS.map((option) => ({
                value: option.value,
                label: t(option.labelKey),
              }))}
              value={props.granularity}
              onValueChange={(value) =>
                props.onGranularityChange(value as TokenUsageGranularity)
              }
            >
              <SelectTrigger id='token-usage-granularity' className='w-32'>
                <SelectValue placeholder={t('Select time granularity')} />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {USAGE_GRANULARITY_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {t(option.labelKey)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
        </div>
      </div>
    </div>
  )
}
