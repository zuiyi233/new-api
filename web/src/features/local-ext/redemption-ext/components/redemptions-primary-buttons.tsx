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
import { BarChart3, FileDown, Plus, Upload } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { exportRowsToCSV } from '@/features/local-ext/common/lib/download'

import type { Redemption } from '../types'
import { useRedemptions } from './redemptions-provider'

const EXPORT_COLUMNS: { key: keyof Redemption; label: string }[] = [
  { key: 'id', label: 'id' },
  { key: 'name', label: 'name' },
  { key: 'key', label: 'key' },
  { key: 'status', label: 'status' },
  { key: 'quota', label: 'quota' },
  { key: 'created_time', label: 'created_time' },
  { key: 'expired_time', label: 'expired_time' },
  { key: 'redeemed_time', label: 'redeemed_time' },
  { key: 'used_user_id', label: 'used_user_id' },
]

export function RedemptionsPrimaryButtons() {
  const { t } = useTranslation()
  const { setOpen, currentPageDataRef } = useRedemptions()

  const handleExportCurrentPage = () => {
    const rows = currentPageDataRef.current
    if (rows.length === 0) {
      toast.error(t('No redemption codes to export'))
      return
    }
    exportRowsToCSV(rows, EXPORT_COLUMNS, 'redemption-codes.csv')
    toast.success(t('Redemption codes exported successfully'))
  }

  return (
    <div className='flex flex-wrap gap-2'>
      <Button type='button' size='sm' onClick={() => setOpen('create')}>
        <Plus className='h-4 w-4' />
        {t('Create Code')}
      </Button>
      <Button
        type='button'
        size='sm'
        variant='outline'
        onClick={() => setOpen('import')}
      >
        <Upload className='h-4 w-4' />
        {t('Import CSV')}
      </Button>
      <Button
        type='button'
        size='sm'
        variant='outline'
        onClick={() => setOpen('batchSummary')}
      >
        <BarChart3 className='h-4 w-4' />
        {t('Batch Summary')}
      </Button>
      <Button
        type='button'
        size='sm'
        variant='outline'
        onClick={handleExportCurrentPage}
      >
        <FileDown className='h-4 w-4' />
        {t('Export current page')}
      </Button>
    </div>
  )
}
