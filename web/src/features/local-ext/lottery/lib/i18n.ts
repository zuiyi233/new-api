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

import type { LotteryPrize, LotteryTypeInfo } from '../api'

const DEFAULT_TYPE_NAMES: Record<string, string> = {
  wheel: 'Lucky Wheel',
  scratch: 'Scratch Card',
  egg: 'Smash the Egg',
  shake: 'Shake & Win',
}

const DEFAULT_TYPE_DESCRIPTIONS: Record<string, string> = {
  wheel: 'Spin the wheel and win big prizes!',
  scratch: 'Scratch to reveal your hidden prize!',
  egg: 'Smash golden eggs for amazing rewards!',
  shake: 'Shake your device to win lucky prizes!',
}

function localizeText(
  t: TFunction<'translation', undefined>,
  value: string | undefined,
  fallback = ''
): string {
  if (!value) return fallback
  return t(value, { defaultValue: value })
}

export function localizeLotteryTypeName(
  t: TFunction<'translation', undefined>,
  typeInfo: LotteryTypeInfo
): string {
  const fallback = DEFAULT_TYPE_NAMES[typeInfo.type] ?? typeInfo.type
  return localizeText(t, typeInfo.name, t(fallback, { defaultValue: fallback }))
}

export function localizeLotteryTypeDescription(
  t: TFunction<'translation', undefined>,
  typeInfo: LotteryTypeInfo
): string {
  const fallback = DEFAULT_TYPE_DESCRIPTIONS[typeInfo.type] ?? ''
  return localizeText(
    t,
    typeInfo.description,
    fallback ? t(fallback, { defaultValue: fallback }) : ''
  )
}

export function localizeLotteryPrizeName(
  t: TFunction<'translation', undefined>,
  prize: LotteryPrize
): string {
  return localizeText(t, prize.name, prize.id)
}
