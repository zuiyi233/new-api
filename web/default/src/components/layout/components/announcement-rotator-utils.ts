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
  DEFAULT_ROW_HEIGHT_PX,
  DEFAULT_VISIBLE_ROWS,
  MAX_ROW_HEIGHT_PX,
  MAX_VISIBLE_ROWS,
  MIN_ROW_HEIGHT_PX,
  MIN_VISIBLE_ROWS,
  ROTATOR_BORDER_PX,
  ROTATOR_ROW_GAP_PX,
  ROTATOR_VERTICAL_PADDING_PX,
} from './announcement-rotator-constants'

function clampInteger(
  value: number,
  min: number,
  max: number,
  fallback: number
) {
  if (!Number.isFinite(value)) {
    return fallback
  }
  return Math.min(max, Math.max(min, Math.round(value)))
}

export function getAnnouncementRotatorHeightPx(
  heightPx?: number,
  visibleCount?: number,
  announcementCount?: number
) {
  const rowHeight = clampInteger(
    heightPx ?? DEFAULT_ROW_HEIGHT_PX,
    MIN_ROW_HEIGHT_PX,
    MAX_ROW_HEIGHT_PX,
    DEFAULT_ROW_HEIGHT_PX
  )
  const configuredRows = clampInteger(
    visibleCount ?? DEFAULT_VISIBLE_ROWS,
    MIN_VISIBLE_ROWS,
    MAX_VISIBLE_ROWS,
    DEFAULT_VISIBLE_ROWS
  )
  const actualRows =
    typeof announcementCount === 'number' && announcementCount > 0
      ? Math.min(configuredRows, announcementCount)
      : configuredRows
  return (
    rowHeight * actualRows +
    ROTATOR_VERTICAL_PADDING_PX +
    ROTATOR_BORDER_PX +
    ROTATOR_ROW_GAP_PX * Math.max(0, actualRows - 1)
  )
}
