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

import { SubscriptionCodesDeleteDialog } from './subscription-codes-delete-dialog'
import { SubscriptionCodesMutateDrawer } from './subscription-codes-mutate-drawer'
import { useSubscriptionCodes } from './subscription-codes-provider'

export function SubscriptionCodesDialogs() {
  const { open, setOpen, currentRow, triggerRefresh } = useSubscriptionCodes()
  const isUpdate = open === 'update'

  return (
    <>
      <SubscriptionCodesMutateDrawer
        key={`${open}-${isUpdate ? currentRow?.id : 'create'}`}
        open={open === 'create' || isUpdate}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        currentRow={isUpdate ? currentRow || undefined : undefined}
      />
      <SubscriptionCodesDeleteDialog />
      <CodeCsvImportDrawer
        open={open === 'import'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        onImported={triggerRefresh}
        apiBasePath='/api/subscription-code'
        templateKey='subscription_code'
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
                plan_id: currentRow.plan_id,
              }
            : null
        }
        apiBasePath='/api/subscription-code'
      />
      <CodeBatchSummaryDialog
        open={open === 'batchSummary'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        apiBasePath='/api/subscription-code'
        codeType='subscription_code'
      />
      <OperationHistoryDialog
        key={open === 'history' ? 'history-open' : 'history-closed'}
        open={open === 'history'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        codeType='subscription_code'
      />
    </>
  )
}
