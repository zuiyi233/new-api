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
import { useQuery } from '@tanstack/react-query'
import { useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DISABLED_ROW_DESKTOP,
  DISABLED_ROW_MOBILE,
  DataTablePage,
  useDataTable,
} from '@/components/data-table'
import { useLocalTableUrlState } from '@/features/local-ext/common/hooks/use-local-table-url-state'
import { useMediaQuery } from '@/hooks'
import { createServerError } from '@/lib/server-error-message'

import { getRegistrationCodes, searchRegistrationCodes } from '../api'
import {
  ERROR_MESSAGES,
  REGISTRATION_CODE_STATUS,
  getRegistrationCodeStatusOptions,
} from '../constants'
import {
  isRegistrationCodeExpired,
  isRegistrationCodeExhausted,
} from '../lib'
import type { GetRegistrationCodesParams, RegistrationCode } from '../types'
import { DataTableBulkActions } from './data-table-bulk-actions'
import { useRegistrationCodesColumns } from './registration-codes-columns'
import { useRegistrationCodes } from './registration-codes-provider'

function isDisabledRow(code: RegistrationCode) {
  return (
    code.status !== REGISTRATION_CODE_STATUS.ENABLED ||
    isRegistrationCodeExpired(code.expires_at, code.status) ||
    isRegistrationCodeExhausted(code)
  )
}

export function RegistrationCodesTable() {
  const { t } = useTranslation()
  const columns = useRegistrationCodesColumns()
  const { refreshTrigger, currentPageDataRef } = useRegistrationCodes()
  const isMobile = useMediaQuery('(max-width: 640px)')

  const {
    globalFilter,
    onGlobalFilterChange,
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useLocalTableUrlState({
    pagination: { defaultPage: 1, defaultPageSize: isMobile ? 10 : 20 },
    globalFilter: { enabled: true, key: 'filter' },
    columnFilters: [
      { columnId: 'status', searchKey: 'status', type: 'array' },
      { columnId: 'channel', searchKey: 'channel', type: 'array' },
    ],
  })

  const { data, isLoading, isFetching } = useQuery({
    queryKey: [
      'local-ext',
      'registration-codes',
      pagination.pageIndex + 1,
      pagination.pageSize,
      globalFilter,
      columnFilters,
      refreshTrigger,
    ],
    queryFn: async () => {
      const keyword = globalFilter?.trim() ?? ''
      const params: GetRegistrationCodesParams = {
        p: pagination.pageIndex + 1,
        page_size: pagination.pageSize,
      }

      for (const filter of columnFilters) {
        if (filter.value == null) continue
        const rawValue = Array.isArray(filter.value)
          ? filter.value[0]
          : filter.value
        if (rawValue === undefined || rawValue === null || rawValue === '') {
          continue
        }
        if (filter.id === 'status') {
          params.status = String(rawValue)
        } else if (filter.id === 'channel') {
          params.channel = String(rawValue)
        }
      }

      const result = keyword
        ? await searchRegistrationCodes({ ...params, keyword })
        : await getRegistrationCodes(params)
      if (!result.success) {
        throw createServerError(
          result,
          t(keyword ? ERROR_MESSAGES.SEARCH_FAILED : ERROR_MESSAGES.LOAD_FAILED)
        )
      }

      return {
        items: (result.data?.items || []) as RegistrationCode[],
        total: result.data?.total || 0,
      }
    },
    placeholderData: (previousData) => previousData,
  })

  const tableData = useMemo(() => data?.items ?? [], [data])

  useEffect(() => {
    currentPageDataRef.current = tableData
  }, [tableData, currentPageDataRef])

  const { table } = useDataTable<RegistrationCode>({
    data: tableData,
    columns,
    enableRowSelection: true,
    getRowId: (row) => String(row.id),
    columnFilters,
    globalFilter,
    pagination,
    onPaginationChange,
    onGlobalFilterChange,
    onColumnFiltersChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: data?.total || 0,
    ensurePageInRange,
  })

  const statusOptions = useMemo(
    () => getRegistrationCodeStatusOptions(t),
    [t]
  )

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={isLoading}
      isFetching={isFetching}
      emptyTitle={t('No registration codes found')}
      emptyDescription={t(
        'Create your first registration code to get started.'
      )}
      skeletonKeyPrefix='registration-codes-skeleton'
      applyHeaderSize
      toolbarProps={{
        searchPlaceholder: t('Filter registration codes...'),
        searchDebounceMs: 500,
        filters: [
          {
            columnId: 'status',
            title: t('Status'),
            options: statusOptions,
            singleSelect: true,
          },
        ],
      }}
      getRowClassName={(row, { isMobile: mobile }) => {
        if (!isDisabledRow(row.original)) return undefined
        return mobile ? DISABLED_ROW_MOBILE : DISABLED_ROW_DESKTOP
      }}
      bulkActions={<DataTableBulkActions table={table} />}
    />
  )
}
