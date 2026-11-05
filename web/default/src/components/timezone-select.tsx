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
import { useMemo } from 'react'
import { toIntlLocale } from '@/i18n/languages'
import { useTranslation } from 'react-i18next'
import {
  COMMON_TIMEZONES,
  formatTimeInTimezone,
  isValidTimezone,
  timezoneLabel,
} from '@/lib/timezone'
import { useNow } from '@/hooks/use-now'
import { Combobox } from '@/components/ui/combobox'

interface TimezoneSelectProps {
  value: string
  onChange: (value: string) => void
  id?: string
  disabled?: boolean
  className?: string
}

/**
 * Timezone picker for schedules and the peak window.
 *
 * The stored value stays the IANA name the backend expects, but every option is
 * labelled the way an operator reads it — localized zone name, UTC offset, and
 * the wall-clock time there right now — so "Asia/Shanghai" never has to be
 * decoded by hand. Any IANA name can still be typed for zones not listed.
 */
export function TimezoneSelect(props: TimezoneSelectProps) {
  const { t, i18n } = useTranslation()
  const now = useNow()
  const locale = toIntlLocale(i18n.language)
  const valid = isValidTimezone(props.value)

  const options = useMemo(() => {
    const zones = Array.from(
      new Set([props.value.trim(), ...COMMON_TIMEZONES].filter(Boolean))
    )
    return zones.map((zone) => ({
      value: zone,
      label: isValidTimezone(zone)
        ? timezoneLabel(zone, locale, now)
        : `${zone} · ${t('Unknown or unsupported timezone')}`,
    }))
  }, [props.value, locale, now, t])

  return (
    <div className='space-y-1'>
      <Combobox
        id={props.id}
        options={options}
        value={props.value}
        onValueChange={(next) => {
          if (next !== null) {
            props.onChange(next)
          }
        }}
        placeholder={t('Search timezone')}
        emptyText={t('No timezone found')}
        allowCustomValue
        disabled={props.disabled}
        className={props.className}
      />
      <p
        className={
          valid ? 'text-muted-foreground text-xs' : 'text-destructive text-xs'
        }
      >
        {valid
          ? `${timezoneLabel(props.value, locale, now)} · ${t(
              'Current time in this timezone: {{time}}',
              { time: formatTimeInTimezone(now, props.value, locale) }
            )}`
          : t('Unknown or unsupported timezone')}
      </p>
    </div>
  )
}
