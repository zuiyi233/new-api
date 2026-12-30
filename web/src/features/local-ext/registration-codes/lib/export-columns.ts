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
import type { RegistrationCode } from '../types'

export type RegistrationCodeExportColumnKey =
  | 'id'
  | 'name'
  | 'code'
  | 'status'
  | 'batch_no'
  | 'campaign_name'
  | 'channel'
  | 'source_platform'
  | 'external_order_no'
  | 'used_count'
  | 'max_uses'
  | 'expires_at'
  | 'created_at'

export const REGISTRATION_CODE_EXPORT_COLUMN_MAP = {
  id: { key: 'id', label: 'id' },
  name: { key: 'name', label: 'name' },
  code: { key: 'code', label: 'code' },
  status: { key: 'status', label: 'status' },
  batch_no: { key: 'batch_no', label: 'batch_no' },
  campaign_name: { key: 'campaign_name', label: 'campaign_name' },
  channel: { key: 'channel', label: 'channel' },
  source_platform: { key: 'source_platform', label: 'source_platform' },
  external_order_no: { key: 'external_order_no', label: 'external_order_no' },
  used_count: { key: 'used_count', label: 'used_count' },
  max_uses: { key: 'max_uses', label: 'max_uses' },
  expires_at: { key: 'expires_at', label: 'expires_at' },
  created_at: { key: 'created_at', label: 'created_at' },
} as const satisfies Record<
  RegistrationCodeExportColumnKey,
  {
    key: keyof RegistrationCode
    label: string
  }
>

export const REGISTRATION_CODE_EXPORT_ALL_COLUMNS_ORDER: RegistrationCodeExportColumnKey[] =
  [
    'id',
    'name',
    'code',
    'status',
    'batch_no',
    'campaign_name',
    'channel',
    'source_platform',
    'external_order_no',
    'used_count',
    'max_uses',
    'expires_at',
    'created_at',
  ]

export const REGISTRATION_CODE_EXPORT_COMMON_COLUMNS: RegistrationCodeExportColumnKey[] =
  ['name', 'code', 'status', 'batch_no', 'used_count', 'max_uses', 'expires_at']

export const REGISTRATION_CODE_EXPORT_CODE_ONLY_COLUMNS: RegistrationCodeExportColumnKey[] =
  ['code']

export function buildRegistrationCodeExportColumns(
  keys: RegistrationCodeExportColumnKey[]
): Array<{ key: keyof RegistrationCode; label: string }> {
  const uniqueKeys = [...new Set(keys)]
  return uniqueKeys.map((key) => REGISTRATION_CODE_EXPORT_COLUMN_MAP[key])
}
