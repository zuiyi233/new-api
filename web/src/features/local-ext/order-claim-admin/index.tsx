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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import { CheckCircle2, Eye } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { SectionPageLayout } from '@/components/layout'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { TableId } from '@/components/table-id'
import { Button } from '@/components/ui/button'
import { useMediaQuery } from '@/hooks'
import { useLocalTableUrlState } from '@/features/local-ext/common/hooks/use-local-table-url-state'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { formatTimestampToDate } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'

import { getAllClaims } from './api'
import { ReviewClaimDialog } from './components/review-claim-dialog'
import { ORDER_CLAIM_STATUS_VALUES } from './constants'
import type { GetOrderClaimsAdminParams, OrderClaimAdmin } from './types'

function getClaimStatusVariant(status?: string): StatusVariant {
  if (status === 'approved') return 'success'
  if (status === 'rejected') return 'danger'
  if (status === 'pending_review') return 'warning'
  return 'neutral'
}

function getClaimStatusLabelKey(status?: string): string {
  if (status === 'approved') return 'Approved'
  if (status === 'rejected') return 'Rejected'
  if (status === 'pending_review') return 'Pending Review'
  return status || 'Pending Review'
}

function getGrantTypeLabelKey(grantType?: string): string {
  switch (grantType) {
    case 'subscription':
      return 'Subscription'
    case 'subscription_code':
      return 'Subscription Code'
    case 'registration_code':
      return 'Registration Code'
    case 'redemption':
      return 'Redemption'
    default:
      return '-'
  }
}

function useOrderClaimsAdminColumns(
  onReview: (claim: OrderClaimAdmin) => void,
  onCopyCode: (code?: string) => void
): ColumnDef<OrderClaimAdmin>[] {
  const { t } = useTranslation()
  return [
    {
      accessorKey: 'id',
      meta: { label: t('ID'), mobileHidden: true },
      header: t('ID'),
      cell: ({ row }) => (
        <TableId value={row.original.id} className='w-[64px]' />
      ),
    },
    {
      accessorKey: 'external_order_no',
      meta: { label: t('External Order No'), mobileTitle: true },
      header: t('External Order No'),
      cell: ({ row }) => (
        <div className='max-w-[180px] truncate font-medium'>
          {row.original.external_order_no || '-'}
        </div>
      ),
    },
    {
      accessorKey: 'claimed_product',
      meta: { label: t('Claimed Product'), mobileHidden: true },
      header: t('Claimed Product'),
      cell: ({ row }) => (
        <div className='max-w-[160px] truncate'>
          {row.original.claimed_product || '-'}
        </div>
      ),
    },
    {
      accessorKey: 'claim_status',
      meta: { label: t('Status'), mobileBadge: true },
      header: t('Status'),
      cell: ({ row }) => (
        <StatusBadge
          label={t(getClaimStatusLabelKey(row.original.claim_status))}
          variant={getClaimStatusVariant(row.original.claim_status)}
          copyable={false}
        />
      ),
    },
    {
      accessorKey: 'grant_type',
      meta: { label: t('Grant Type'), mobileHidden: true },
      header: t('Grant Type'),
      cell: ({ row }) => (
        <div className='max-w-[150px] truncate text-xs'>
          {t(getGrantTypeLabelKey(row.original.grant_type))}
        </div>
      ),
    },
    {
      accessorKey: 'granted_code',
      meta: { label: t('Granted Code'), mobileHidden: true },
      header: t('Granted Code'),
      cell: ({ row }) => {
        const code = row.original.granted_code
        if (!code) return <span>-</span>
        return (
          <button
            type='button'
            className='font-mono text-xs hover:underline'
            onClick={() => onCopyCode(code)}
            title={code}
          >
            {code}
          </button>
        )
      },
    },
    {
      accessorKey: 'created_at',
      meta: { label: t('Created At'), mobileHidden: true },
      header: t('Created At'),
      cell: ({ row }) => (
        <div className='w-[140px]'>
          {formatTimestampToDate(row.original.created_at)}
        </div>
      ),
    },
    {
      id: 'actions',
      meta: { label: t('Actions') },
      header: t('Actions'),
      cell: ({ row }) => {
        const pendingReview = row.original.claim_status === 'pending_review'
        return (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            onClick={() => onReview(row.original)}
          >
            {pendingReview ? (
              <CheckCircle2 className='size-4' />
            ) : (
              <Eye className='size-4' />
            )}
            {pendingReview ? t('Review') : t('View')}
          </Button>
        )
      },
    },
  ]
}

export function OrderClaimAdmin() {
  const { t } = useTranslation()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const queryClient = useQueryClient()

  const [manualReviewOpen, setManualReviewOpen] = useState(false)
  const [manualClaimId, setManualClaimId] = useState<number | null>(null)
  const [dismissedAutoOpenKey, setDismissedAutoOpenKey] = useState('')

  const {
    globalFilter,
    onGlobalFilterChange,
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
    search,
  } = useLocalTableUrlState({
    pagination: { defaultPage: 1, defaultPageSize: isMobile ? 10 : 20 },
    globalFilter: { enabled: true, key: 'filter' },
    columnFilters: [
      { columnId: 'claim_status', searchKey: 'claim_status', type: 'array' },
    ],
  })

  const searchRecord = search as Record<string, unknown>
  const claimIdFromUrl = Number(searchRecord.claimId || 0)
  const claimIdLegacy = Number(searchRecord.claim_id || 0)
  const claimIdFromSearch =
    claimIdFromUrl > 0 ? claimIdFromUrl : claimIdLegacy
  const autoOpenRaw = searchRecord.autoOpen ?? searchRecord.auto_open
  const autoOpenFromUrl =
    autoOpenRaw === true ||
    autoOpenRaw === 1 ||
    autoOpenRaw === '1' ||
    autoOpenRaw === 'true'
  const autoOpenKey = `${claimIdFromSearch}-${String(autoOpenRaw ?? '')}`
  const autoOpenActive =
    autoOpenFromUrl &&
    claimIdFromSearch > 0 &&
    dismissedAutoOpenKey !== autoOpenKey

  const reviewOpen = manualReviewOpen || autoOpenActive
  let currentClaimId: number | null = null
  if (manualReviewOpen) {
    currentClaimId = manualClaimId
  } else if (autoOpenActive) {
    currentClaimId = claimIdFromSearch
  }

  const { data, isLoading, isFetching } = useQuery({
    queryKey: [
      'local-ext',
      'order-claims-admin',
      pagination.pageIndex + 1,
      pagination.pageSize,
      globalFilter,
      columnFilters,
    ],
    queryFn: async () => {
      const params: GetOrderClaimsAdminParams = {
        p: pagination.pageIndex + 1,
        page_size: pagination.pageSize,
      }
      const keyword = globalFilter?.trim()
      if (keyword) {
        params.keyword = keyword
      }
      for (const filter of columnFilters) {
        if (filter.id !== 'claim_status' || filter.value == null) continue
        const values = Array.isArray(filter.value)
          ? filter.value
          : [filter.value]
        const status = values.map((value) => String(value)).find(Boolean)
        if (status) {
          params.claim_status = status
        }
      }
      const result = await getAllClaims(params)
      if (!result.success) {
        throw createServerError(result, t('Failed to load order claims'))
      }
      return {
        items: result.data?.items ?? [],
        total: result.data?.total ?? 0,
      }
    },
    placeholderData: (prev) => prev,
  })

  const tableData = data?.items ?? []

  const openReview = (claim: OrderClaimAdmin) => {
    setManualClaimId(claim.id)
    setManualReviewOpen(true)
  }

  const handleReviewOpenChange = (open: boolean) => {
    if (open) return
    if (autoOpenActive) {
      setDismissedAutoOpenKey(autoOpenKey)
    }
    setManualReviewOpen(false)
    setManualClaimId(null)
  }

  const handleReviewed = () => {
    void queryClient.invalidateQueries({
      queryKey: ['local-ext', 'order-claims-admin'],
    })
  }

  const onCopyCode = async (code?: string) => {
    if (!code) return
    const copied = await copyToClipboard(code)
    if (copied) {
      toast.success(t('Copied'))
    } else {
      toast.error(t('Copy failed'))
    }
  }

  const columns = useOrderClaimsAdminColumns(openReview, onCopyCode)
  const claimStatusOptions = useMemo(
    () =>
      ORDER_CLAIM_STATUS_VALUES.map((value) => ({
        label: t(getClaimStatusLabelKey(value)),
        value,
      })),
    [t]
  )

  const { table } = useDataTable({
    data: tableData,
    columns,
    getRowId: (row) => String(row.id),
    globalFilter,
    pagination,
    onPaginationChange,
    onGlobalFilterChange,
    columnFilters,
    onColumnFiltersChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: data?.total ?? 0,
    ensurePageInRange,
  })

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Order Claims Management')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <DataTablePage
          table={table}
          columns={columns}
          isLoading={isLoading}
          isFetching={isFetching}
          emptyTitle={t('No claims found')}
          emptyDescription={t('No order claims have been made yet.')}
          skeletonKeyPrefix='order-claim-admin-skeleton'
          toolbarProps={{
            searchPlaceholder: t('Filter claims...'),
            searchDebounceMs: 500,
            filters: [
              {
                columnId: 'claim_status',
                title: t('Status'),
                options: claimStatusOptions,
                singleSelect: true,
              },
            ],
          }}
        />
      </SectionPageLayout.Content>

      <ReviewClaimDialog
        key={`${currentClaimId ?? 'none'}-${reviewOpen ? 'open' : 'closed'}`}
        open={reviewOpen}
        claimId={currentClaimId}
        onOpenChange={handleReviewOpenChange}
        onReviewed={handleReviewed}
      />
    </SectionPageLayout>
  )
}
