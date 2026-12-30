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
import { CodeBatchSummaryDialog } from '@/features/local-ext/common/components/code-batch-summary-dialog'
import { CodeCsvImportDrawer } from '@/features/local-ext/common/components/code-csv-import-drawer'

import { RedemptionsDeleteDialog } from './redemptions-delete-dialog'
import { RedemptionsMutateDrawer } from './redemptions-mutate-drawer'
import { useRedemptions } from './redemptions-provider'

const REDEMPTIONS_API_BASE = '/api/code-center/redemptions'

export function RedemptionsDialogs() {
  const { open, setOpen, currentRow, triggerRefresh } = useRedemptions()
  const isUpdate = open === 'update'

  return (
    <>
      <RedemptionsMutateDrawer
        key={`${open}-${currentRow?.id ?? 'create'}`}
        open={open === 'create' || isUpdate}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        currentRow={isUpdate ? currentRow || undefined : undefined}
      />
      <RedemptionsDeleteDialog />
      <CodeCsvImportDrawer
        open={open === 'import'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        onImported={triggerRefresh}
        apiBasePath={REDEMPTIONS_API_BASE}
        templateKey='redemption'
      />
      <CodeBatchSummaryDialog
        open={open === 'batchSummary'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        apiBasePath={REDEMPTIONS_API_BASE}
        codeType='redemption'
      />
    </>
  )
}
