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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { exportRowsToCSV } from '@/features/local-ext/common/lib/download'

import {
  REGISTRATION_CODE_EXPORT_COMMON_COLUMNS,
  buildRegistrationCodeExportColumns,
  type RegistrationCodeExportColumnKey,
} from '../lib'
import { ExportColumnsDropdown } from './export-columns-dropdown'
import { useRegistrationCodes } from './registration-codes-provider'

export function RegistrationCodesPrimaryButtons() {
  const { t } = useTranslation()
  const { setOpen, currentPageDataRef } = useRegistrationCodes()
  const [exportColumnKeys, setExportColumnKeys] =
    useState<RegistrationCodeExportColumnKey[]>(
      REGISTRATION_CODE_EXPORT_COMMON_COLUMNS
    )

  const handleExportCurrentPage = () => {
    const rows = currentPageDataRef.current || []
    if (rows.length === 0) {
      toast.error(t('No registration codes to export'))
      return
    }
    exportRowsToCSV(
      rows,
      buildRegistrationCodeExportColumns(exportColumnKeys),
      'registration-codes.csv'
    )
    toast.success(t('Registration codes exported successfully'))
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
      <ExportColumnsDropdown
        value={exportColumnKeys}
        onChange={setExportColumnKeys}
      />
    </div>
  )
}
