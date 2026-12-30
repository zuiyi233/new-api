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
import { OperationHistoryDialog } from '@/features/local-ext/code-center/components/operation-history-dialog'
import { CodeBatchSummaryDialog } from '@/features/local-ext/common/components/code-batch-summary-dialog'
import { CodeCsvImportDrawer } from '@/features/local-ext/common/components/code-csv-import-drawer'
import { CodeUsageDialog } from '@/features/local-ext/common/components/code-usage-dialog'

import { RegistrationCodesDeleteDialog } from './registration-codes-delete-dialog'
import { RegistrationCodesMutateDrawer } from './registration-codes-mutate-drawer'
import { useRegistrationCodes } from './registration-codes-provider'

export function RegistrationCodesDialogs() {
  const { open, setOpen, currentRow, triggerRefresh } = useRegistrationCodes()
  const isUpdate = open === 'update'

  return (
    <>
      <RegistrationCodesMutateDrawer
        key={`${open}-${isUpdate ? currentRow?.id : 'create'}`}
        open={open === 'create' || isUpdate}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        currentRow={isUpdate ? currentRow || undefined : undefined}
      />
      <RegistrationCodesDeleteDialog />
      <CodeCsvImportDrawer
        open={open === 'import'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        onImported={triggerRefresh}
        apiBasePath='/api/registration-code'
        templateKey='registration_code'
      />
      <CodeUsageDialog
        open={open === 'usage'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        record={
          currentRow
            ? {
                id: currentRow.id,
                name: currentRow.name,
                code: currentRow.code,
              }
            : null
        }
        apiBasePath='/api/registration-code'
      />
      <CodeBatchSummaryDialog
        open={open === 'batchSummary'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        apiBasePath='/api/registration-code'
        codeType='registration_code'
      />
      <OperationHistoryDialog
        key={open === 'history' ? 'history-open' : 'history-closed'}
        open={open === 'history'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        codeType='registration_code'
      />
    </>
  )
}
