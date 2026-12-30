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
import { BarChart3, FileDown, History, Plus, Upload } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { exportRowsToCSV } from '@/features/local-ext/common/lib/download'

import type { SubscriptionCode } from '../types'
import { useSubscriptionCodes } from './subscription-codes-provider'

const EXPORT_COLUMNS = [
  { key: 'id' as const, label: 'id' },
  { key: 'name' as const, label: 'name' },
  { key: 'code' as const, label: 'code' },
  { key: 'status' as const, label: 'status' },
  { key: 'plan_id' as const, label: 'plan_id' },
  { key: 'batch_no' as const, label: 'batch_no' },
  { key: 'campaign_name' as const, label: 'campaign_name' },
  { key: 'channel' as const, label: 'channel' },
  { key: 'source_platform' as const, label: 'source_platform' },
  { key: 'external_order_no' as const, label: 'external_order_no' },
  { key: 'used_count' as const, label: 'used_count' },
  { key: 'max_uses' as const, label: 'max_uses' },
  { key: 'expires_at' as const, label: 'expires_at' },
  { key: 'created_at' as const, label: 'created_at' },
]

export function SubscriptionCodesPrimaryButtons() {
  const { t } = useTranslation()
  const { setOpen, currentPageDataRef } = useSubscriptionCodes()

  const handleExportCurrentPage = () => {
    const rows: SubscriptionCode[] = currentPageDataRef.current || []
    if (rows.length === 0) {
      toast.error(t('No subscription codes to export'))
      return
    }
    exportRowsToCSV(rows, EXPORT_COLUMNS, 'subscription-codes.csv')
    toast.success(t('Subscription codes exported successfully'))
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
        onClick={() => setOpen('history')}
      >
        <History className='h-4 w-4' />
        {t('History')}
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
