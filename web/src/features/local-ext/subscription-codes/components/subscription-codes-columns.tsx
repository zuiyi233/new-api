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
import type { ColumnDef } from '@tanstack/react-table'
import { useTranslation } from 'react-i18next'

import { DataTableColumnHeader } from '@/components/data-table'
import { MaskedValueDisplay } from '@/components/masked-value-display'
import { StatusBadge } from '@/components/status-badge'
import { TableId } from '@/components/table-id'
import { Checkbox } from '@/components/ui/checkbox'
import { formatTimestampToDate } from '@/lib/format'

import {
  SUBSCRIPTION_CODE_STATUS,
  SUBSCRIPTION_CODE_STATUSES,
} from '../constants'
import {
  isSubscriptionCodeExpired,
  isSubscriptionCodeExhausted,
} from '../lib'
import type { SubscriptionCode } from '../types'
import { DataTableRowActions } from './data-table-row-actions'

export function useSubscriptionCodesColumns(): ColumnDef<SubscriptionCode>[] {
  const { t } = useTranslation()
  return [
    {
      id: 'select',
      meta: { label: t('Select'), mobileHidden: true },
      header: ({ table }) => (
        <Checkbox
          checked={table.getIsAllPageRowsSelected()}
          indeterminate={table.getIsSomePageRowsSelected()}
          onCheckedChange={(value) => table.toggleAllPageRowsSelected(!!value)}
          aria-label={t('Select all')}
          className='translate-y-[2px]'
        />
      ),
      cell: ({ row }) => (
        <Checkbox
          checked={row.getIsSelected()}
          onCheckedChange={(value) => row.toggleSelected(!!value)}
          aria-label={t('Select row')}
          className='translate-y-[2px]'
        />
      ),
      enableSorting: false,
      enableHiding: false,
      size: 40,
    },
    {
      accessorKey: 'id',
      meta: { label: t('ID'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('ID')} />
      ),
      cell: ({ row }) => (
        <TableId value={row.original.id} className='w-[60px]' />
      ),
      size: 80,
    },
    {
      accessorKey: 'name',
      meta: { label: t('Name'), mobileTitle: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Name')} />
      ),
      cell: ({ row }) => (
        <div className='max-w-[150px] truncate font-medium'>
          {row.original.name}
        </div>
      ),
      size: 180,
    },
    {
      accessorKey: 'code',
      meta: { label: t('Code'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Code')} />
      ),
      cell: ({ row }) => {
        const code = row.original.code
        if (!code) return <span className='text-muted-foreground'>-</span>
        const maskedCode =
          code.length > 16
            ? `${code.slice(0, 8)}${'*'.repeat(8)}${code.slice(-8)}`
            : code
        return (
          <MaskedValueDisplay
            label={t('Full Code')}
            fullValue={code}
            maskedValue={maskedCode}
            copyTooltip={t('Copy code')}
            copyAriaLabel={t('Copy subscription code')}
          />
        )
      },
      enableSorting: false,
      size: 280,
    },
    {
      accessorKey: 'status',
      meta: { label: t('Status'), mobileBadge: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Status')} />
      ),
      cell: ({ row }) => {
        const record = row.original
        if (isSubscriptionCodeExpired(record.expires_at, record.status)) {
          return (
            <StatusBadge
              label={t('Expired')}
              variant='warning'
              showDot
              copyable={false}
            />
          )
        }
        if (
          record.status === SUBSCRIPTION_CODE_STATUS.ENABLED &&
          isSubscriptionCodeExhausted(record)
        ) {
          return (
            <StatusBadge
              label={t('Exhausted')}
              variant='neutral'
              showDot
              copyable={false}
            />
          )
        }
        const statusConfig = SUBSCRIPTION_CODE_STATUSES[record.status]
        if (!statusConfig) return null
        return (
          <StatusBadge
            label={t(statusConfig.labelKey)}
            variant={statusConfig.variant}
            showDot={statusConfig.showDot}
            copyable={false}
          />
        )
      },
      filterFn: (row, id, value) => {
        return value.includes(String(row.getValue(id)))
      },
      size: 120,
    },
    {
      accessorKey: 'plan_id',
      meta: { label: t('Plan ID'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Plan ID')} />
      ),
      cell: ({ row }) => (
        <div className='max-w-[100px] truncate text-xs'>
          #{row.original.plan_id || '-'}
        </div>
      ),
      size: 100,
    },
    {
      accessorKey: 'batch_no',
      meta: { label: t('Batch No'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Batch No')} />
      ),
      cell: ({ row }) => (
        <div className='max-w-[100px] truncate'>
          {row.original.batch_no || '-'}
        </div>
      ),
      size: 130,
    },
    {
      accessorKey: 'channel',
      meta: { label: t('Channel'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Channel')} />
      ),
      cell: ({ row }) => (
        <div className='max-w-[80px] truncate'>
          {row.original.channel || '-'}
        </div>
      ),
      size: 100,
    },
    {
      accessorKey: 'source_platform',
      meta: { label: t('Platform'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Platform')} />
      ),
      cell: ({ row }) => (
        <div className='max-w-[80px] truncate'>
          {row.original.source_platform || '-'}
        </div>
      ),
      size: 100,
    },
    {
      id: 'usage',
      meta: { label: t('Usage'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Usage')} />
      ),
      cell: ({ row }) => {
        const used = Number(row.original.used_count || 0)
        const max = Number(row.original.max_uses || 0)
        return (
          <div className='w-[80px]'>
            {max > 0 ? `${used}/${max}` : `${used}/${t('Unlimited')}`}
          </div>
        )
      },
      size: 100,
    },
    {
      accessorKey: 'expires_at',
      meta: { label: t('Expires'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Expires')} />
      ),
      cell: ({ row }) => {
        const value = row.original.expires_at
        return (
          <div className='w-[120px]'>
            {value === 0 ? t('Never') : formatTimestampToDate(value)}
          </div>
        )
      },
      size: 140,
    },
    {
      accessorKey: 'created_at',
      meta: { label: t('Created'), mobileHidden: true },
      header: ({ column }) => (
        <DataTableColumnHeader column={column} title={t('Created')} />
      ),
      cell: ({ row }) => (
        <div className='w-[120px]'>
          {formatTimestampToDate(row.original.created_at)}
        </div>
      ),
      size: 140,
    },
    {
      id: 'actions',
      meta: { label: t('Actions') },
      header: t('Actions'),
      cell: ({ row }) => <DataTableRowActions row={row} />,
      size: 64,
    },
  ]
}
