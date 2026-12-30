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
import { useMediaQuery } from '@/hooks'
import { createServerError } from '@/lib/server-error-message'

import { getRedemptions, searchRedemptions } from '../api'
import {
  ERROR_MESSAGES,
  REDEMPTION_FILTER_EXPIRED,
  REDEMPTION_STATUS,
  getRedemptionStatusOptions,
} from '../constants'
import { useLocalTableUrlState } from '@/features/local-ext/common/hooks/use-local-table-url-state'
import { isRedemptionExpired } from '../lib'
import type { GetRedemptionsParams, Redemption } from '../types'
import { DataTableBulkActions } from './data-table-bulk-actions'
import { useRedemptionsColumns } from './redemptions-columns'
import { RedemptionsMobileList } from './redemptions-mobile-list'
import { useRedemptions } from './redemptions-provider'

function isDisabledRedemptionRow(redemption: Redemption) {
  return (
    redemption.status !== REDEMPTION_STATUS.ENABLED ||
    isRedemptionExpired(redemption.expired_time, redemption.status)
  )
}

export function RedemptionsTable() {
  const { t } = useTranslation()
  const columns = useRedemptionsColumns()
  const { refreshTrigger, currentPageDataRef } = useRedemptions()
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
    columnFilters: [{ columnId: 'status', searchKey: 'status', type: 'array' }],
  })

  const { data, isLoading, isFetching } = useQuery({
    queryKey: [
      'local-ext-redemptions',
      pagination.pageIndex + 1,
      pagination.pageSize,
      globalFilter,
      columnFilters,
      refreshTrigger,
    ],
    queryFn: async () => {
      const keyword = globalFilter?.trim() ?? ''
      const params: GetRedemptionsParams = {
        p: pagination.pageIndex + 1,
        page_size: pagination.pageSize,
      }

      for (const filter of columnFilters) {
        if (filter.value == null) continue
        const rawValues = Array.isArray(filter.value)
          ? filter.value
          : [filter.value]
        const values = rawValues
          .map((value) => String(value))
          .filter((value) => value !== '')
        if (values.length === 0) continue

        if (filter.id === 'status') {
          if (values.includes(REDEMPTION_FILTER_EXPIRED)) {
            params.availability = REDEMPTION_FILTER_EXPIRED
          } else {
            params.status = values[0]
          }
          continue
        }
        if (filter.id === 'benefit_type') {
          params.benefit_type = values[0]
        }
      }

      const result = keyword
        ? await searchRedemptions({ ...params, keyword })
        : await getRedemptions(params)

      if (!result.success) {
        throw createServerError(
          result,
          t(keyword ? ERROR_MESSAGES.SEARCH_FAILED : ERROR_MESSAGES.LOAD_FAILED)
        )
      }

      return {
        items: result.data?.items || [],
        total: result.data?.total || 0,
      }
    },
    placeholderData: (previousData) => previousData,
  })

  const redemptions = useMemo(() => data?.items || [], [data])

  useEffect(() => {
    currentPageDataRef.current = redemptions
  }, [redemptions, currentPageDataRef])

  const { table } = useDataTable({
    data: redemptions,
    columns,
    enableRowSelection: true,
    getRowId: (row) => String(row.id),
    columnFilters,
    globalFilter,
    pagination,
    globalFilterFn: (row, _columnId, filterValue) => {
      const name = String(row.getValue('name')).toLowerCase()
      const id = String(row.getValue('id'))
      const searchValue = String(filterValue).toLowerCase()

      return name.includes(searchValue) || id.includes(searchValue)
    },
    onPaginationChange,
    onGlobalFilterChange,
    onColumnFiltersChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: data?.total || 0,
    ensurePageInRange,
  })

  const redemptionStatusOptions = useMemo(
    () => getRedemptionStatusOptions(t),
    [t]
  )

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={isLoading}
      isFetching={isFetching}
      emptyTitle={t('No Redemption Codes Found')}
      emptyDescription={t(
        'No redemption codes available. Create your first redemption code to get started.'
      )}
      skeletonKeyPrefix='redemptions-skeleton'
      applyHeaderSize
      toolbarProps={{
        searchPlaceholder: t('Filter by name or ID...'),
        searchDebounceMs: 500,
        filters: [
          {
            columnId: 'status',
            title: t('Status'),
            options: redemptionStatusOptions,
            singleSelect: true,
          },
        ],
      }}
      mobile={<RedemptionsMobileList table={table} isLoading={isLoading} />}
      getRowClassName={(row, { isMobile: mobile }) => {
        if (!isDisabledRedemptionRow(row.original)) return undefined
        return mobile ? DISABLED_ROW_MOBILE : DISABLED_ROW_DESKTOP
      }}
      bulkActions={<DataTableBulkActions table={table} />}
    />
  )
}
