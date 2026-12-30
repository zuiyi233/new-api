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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Eye } from 'lucide-react'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { SectionPageLayout } from '@/components/layout'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import {
  getPublicationDetail,
  getPublications,
  publishCodes,
} from './api'
import type { CodeDelivery, CodeDeliveryOperationLog } from './types'

type ActionType = 'reissue' | 'revoke' | 'rollback'

type ActionFormState = {
  action: ActionType
  delivery_channel: string
  revoke_reason: string
  notes: string
}

const PAGE_SIZE = 20

const DEFAULT_ACTION_FORM: ActionFormState = {
  action: 'reissue',
  delivery_channel: '',
  revoke_reason: '',
  notes: '',
}

const SKELETON_KEYS = [
  'publication-skeleton-1',
  'publication-skeleton-2',
  'publication-skeleton-3',
  'publication-skeleton-4',
]

function getPublicationStatusVariant(status?: string): StatusVariant {
  switch (status) {
    case 'revoked':
      return 'danger'
    case 'used':
      return 'success'
    case 'claimed':
      return 'success'
    case 'delivered':
      return 'info'
    case 'published':
      return 'blue'
    case 'pending_delivery':
      return 'warning'
    default:
      return 'neutral'
  }
}

function getPublicationStatusLabelKey(status?: string): string {
  switch (status) {
    case 'revoked':
      return 'Revoked'
    case 'used':
      return 'Used'
    case 'claimed':
      return 'Claimed'
    case 'delivered':
      return 'Delivered'
    case 'published':
      return 'Published'
    case 'pending_delivery':
      return 'Pending Delivery'
    default:
      return status || '-'
  }
}

function getOperationTypeLabelKey(type?: string): string {
  switch (type) {
    case 'publish':
      return 'Publish'
    case 'mark_pending_delivery':
      return 'Mark Pending Delivery'
    case 'mark_delivered':
      return 'Mark Delivered'
    case 'mark_claimed':
      return 'Mark Claimed'
    case 'mark_used':
      return 'Mark Used'
    case 'mark_revoked':
      return 'Mark Revoked'
    case 'reissue':
      return 'Reissue'
    case 'rollback':
      return 'Rollback'
    default:
      return type || '-'
  }
}

export function CodePublication() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const [selectedPublicationId, setSelectedPublicationId] = useState<
    number | null
  >(null)
  const [actionForm, setActionForm] =
    useState<ActionFormState>(DEFAULT_ACTION_FORM)
  const [detailOpen, setDetailOpen] = useState(false)
  const [currentPage, setCurrentPage] = useState(1)

  const { data: listData, isLoading } = useQuery({
    queryKey: ['local-ext', 'code-publications', currentPage, PAGE_SIZE],
    queryFn: async () => {
      const result = await getPublications(currentPage, PAGE_SIZE)
      if (!result.success) {
        throw createServerError(result, t('Failed to load publications'))
      }
      return result.data
    },
  })

  const publications = listData?.items ?? []
  const totalCount = listData?.total || 0
  const totalPages = Math.max(1, Math.ceil(totalCount / PAGE_SIZE))

  const { data: detailData, isFetching: detailLoading } = useQuery({
    queryKey: [
      'local-ext',
      'code-publication-detail',
      selectedPublicationId,
    ],
    queryFn: async () => {
      if (!selectedPublicationId) return null
      const res = await getPublicationDetail(selectedPublicationId)
      if (!res.success) {
        throw createServerError(res, t('Failed to load publication detail'))
      }
      return res.data || null
    },
    enabled: detailOpen && selectedPublicationId != null,
  })

  const selectedPublication =
    publications.find((item) => item.id === selectedPublicationId) || null

  const actionMutation = useMutation({
    mutationFn: async () => {
      if (!selectedPublicationId) {
        throw new Error(t('Select a publication from the list first'))
      }
      if (actionForm.action === 'revoke' && !actionForm.revoke_reason.trim()) {
        throw new Error(t('Revoke reason is required'))
      }
      const res = await publishCodes({
        publication_id: selectedPublicationId,
        action: actionForm.action,
        delivery_channel: actionForm.delivery_channel.trim(),
        revoke_reason: actionForm.revoke_reason.trim(),
        notes: actionForm.notes.trim(),
      })
      if (!res.success) {
        throw createServerError(res, t('Action failed'))
      }
      return res
    },
    onSuccess: async (res) => {
      toast.success(res.message || t('Action applied successfully'))
      await queryClient.invalidateQueries({
        queryKey: ['local-ext', 'code-publications'],
      })
      if (selectedPublicationId) {
        await queryClient.invalidateQueries({
          queryKey: [
            'local-ext',
            'code-publication-detail',
            selectedPublicationId,
          ],
        })
      }
      setActionForm(DEFAULT_ACTION_FORM)
    },
    onError: (error) => {
      handleServerError(error, t('Action failed'))
    },
  })

  const copyGrantedCode = async () => {
    const value = detailData?.publication?.code_value
    if (!value) return
    const copied = await copyToClipboard(value)
    if (copied) {
      toast.success(t('Copied'))
    } else {
      toast.error(t('Copy failed'))
    }
  }

  const renderDelivery = (delivery: CodeDelivery) => (
    <div key={delivery.id} className='rounded-md border p-3 text-xs'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <span className='font-medium'>
          #{delivery.id} / {t('Attempt')} {delivery.attempt_no}
        </span>
        <StatusBadge
          label={t(getPublicationStatusLabelKey(delivery.delivery_status))}
          variant={getPublicationStatusVariant(delivery.delivery_status)}
          copyable={false}
        />
      </div>
      <div className='text-muted-foreground mt-1 grid gap-1'>
        <span>
          {t('Operation Type')}:{' '}
          {t(getOperationTypeLabelKey(delivery.operation_type))}
        </span>
        <span>
          {t('Delivery Channel')}: {delivery.delivery_channel || '-'}
        </span>
        <span>{t('Revoke Reason')}: {delivery.revoke_reason || '-'}</span>
        <span>
          {t('Created At')}: {formatTimestampToDate(delivery.created_at)}
        </span>
      </div>
    </div>
  )

  const renderLog = (log: CodeDeliveryOperationLog) => (
    <div key={log.id} className='rounded-md border p-3 text-xs'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <span className='font-medium'>#{log.id}</span>
        <span>{formatTimestampToDate(log.created_at)}</span>
      </div>
      <div className='text-muted-foreground mt-1 grid gap-1'>
        <span>
          {t('Operation Type')}: {t(getOperationTypeLabelKey(log.operation_type))}
        </span>
        <span>
          {t('Transition')}: {log.from_status || '-'} → {log.to_status || '-'}
        </span>
        <span>
          {t('Operator')}: {log.operator_name || `#${log.operator_id || 0}`}
        </span>
        <span>
          {t('Delivery Channel')}: {log.delivery_channel || '-'}
        </span>
        <span>{t('Revoke Reason')}: {log.revoke_reason || '-'}</span>
        <span>{t('Notes')}: {log.notes || '-'}</span>
      </div>
    </div>
  )

  let detailContent: ReactNode = null
  if (!selectedPublicationId) {
    detailContent = (
      <p className='text-muted-foreground text-sm'>
        {t('Select a publication first.')}
      </p>
    )
  } else if (detailLoading || !detailData) {
    detailContent = (
      <p className='text-muted-foreground text-sm'>
        {t('Loading detail...')}
      </p>
    )
  } else {
    detailContent = (
      <div className='space-y-4'>
        <div className='grid gap-2 rounded-md border p-3 text-sm sm:grid-cols-2'>
          <div>
            <span className='text-muted-foreground'>ID:</span>{' '}
            #{detailData.publication.id}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Status')}:</span>{' '}
            <StatusBadge
              label={t(
                getPublicationStatusLabelKey(
                  detailData.publication.publication_status
                )
              )}
              variant={getPublicationStatusVariant(
                detailData.publication.publication_status
              )}
              copyable={false}
            />
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Code Type')}:</span>{' '}
            {detailData.publication.code_type}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Code ID')}:</span>{' '}
            {detailData.publication.code_id}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>{t('Code Value')}:</span>{' '}
            {detailData.publication.code_value ? (
              <button
                type='button'
                className='font-mono text-xs hover:underline'
                onClick={() => {
                  void copyGrantedCode()
                }}
              >
                {detailData.publication.code_value}
              </button>
            ) : (
              '-'
            )}
          </div>
          <div>
            <span className='text-muted-foreground'>
              {t('Target User ID')}:
            </span>{' '}
            {detailData.publication.target_user_id || '-'}
          </div>
          <div>
            <span className='text-muted-foreground'>
              {t('Target Contact')}:
            </span>{' '}
            {detailData.publication.target_contact || '-'}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Order Claim ID')}:</span>{' '}
            {detailData.publication.order_claim_id || '-'}
          </div>
          <div>
            <span className='text-muted-foreground'>
              {t('Publication Channel')}:
            </span>{' '}
            {detailData.publication.publication_channel || '-'}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Created At')}:</span>{' '}
            {formatTimestampToDate(detailData.publication.created_at)}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Published At')}:</span>{' '}
            {formatTimestampToDate(detailData.publication.published_at)}
          </div>
        </div>

        {detailData.order_claim ? (
          <div className='rounded-md border p-3 text-sm'>
            <p className='mb-1 font-medium'>{t('Order Claim')}</p>
            <div className='text-muted-foreground grid gap-1'>
              <span>
                #{detailData.order_claim.id} · {detailData.order_claim.claim_status}
              </span>
              <span>
                {detailData.order_claim.source_platform || '-'} /{' '}
                {detailData.order_claim.external_order_no || '-'}
              </span>
              <span>{detailData.order_claim.claimed_product || '-'}</span>
              <span>{detailData.order_claim.buyer_contact || '-'}</span>
            </div>
          </div>
        ) : null}

        {detailData.code_object ? (
          <div className='rounded-md border p-3 text-sm'>
            <p className='mb-1 font-medium'>{t('Code Object')}</p>
            <div className='text-muted-foreground grid gap-1'>
              <span>
                {t('Type')}: {detailData.code_object.code_type} /{' '}
                {t('Object ID')}: {detailData.code_object.object_id}
              </span>
              <span>
                {t('Name')}: {detailData.code_object.name || '-'}
              </span>
              <span>
                {t('Status')}:{' '}
                {detailData.code_object.status_text ||
                  detailData.code_object.status ||
                  '-'}
              </span>
              <span>
                {t('Plan')}: {detailData.code_object.plan_title || '-'}
              </span>
            </div>
          </div>
        ) : null}

        <div className='space-y-2'>
          <p className='font-medium'>
            {t('Deliveries')} ({detailData.deliveries.length})
          </p>
          {detailData.deliveries.length === 0 ? (
            <p className='text-muted-foreground text-sm'>-</p>
          ) : (
            <div className='grid gap-2'>
              {detailData.deliveries.map(renderDelivery)}
            </div>
          )}
        </div>

        <div className='space-y-2'>
          <p className='font-medium'>
            {t('Operation Logs')} ({detailData.operation_logs.length})
          </p>
          {detailData.operation_logs.length === 0 ? (
            <p className='text-muted-foreground text-sm'>-</p>
          ) : (
            <div className='grid gap-2'>
              {detailData.operation_logs.map(renderLog)}
            </div>
          )}
        </div>
      </div>
    )
  }

  let listContent: ReactNode
  if (isLoading) {
    listContent = (
      <div className='space-y-2'>
        {SKELETON_KEYS.map((key) => (
          <div key={key} className='bg-muted h-12 animate-pulse rounded' />
        ))}
      </div>
    )
  } else if (publications.length === 0) {
    listContent = (
      <p className='text-muted-foreground text-sm'>
        {t('No publications yet.')}
      </p>
    )
  } else {
    listContent = (
      <div className='overflow-x-auto rounded-md border'>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>ID</TableHead>
              <TableHead>{t('Code Type')}</TableHead>
              <TableHead>{t('External Order No')}</TableHead>
              <TableHead>{t('Claimed Product')}</TableHead>
              <TableHead>{t('Status')}</TableHead>
              <TableHead>{t('Actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {publications.map((publication) => {
              const active = publication.id === selectedPublicationId
              return (
                <TableRow key={publication.id}>
                  <TableCell>#{publication.id}</TableCell>
                  <TableCell>{publication.code_type}</TableCell>
                  <TableCell>{publication.external_order_no || '-'}</TableCell>
                  <TableCell>{publication.claimed_product || '-'}</TableCell>
                  <TableCell>
                    <StatusBadge
                      label={t(
                        getPublicationStatusLabelKey(
                          publication.publication_status
                        )
                      )}
                      variant={getPublicationStatusVariant(
                        publication.publication_status
                      )}
                      copyable={false}
                    />
                  </TableCell>
                  <TableCell>
                    <div className='flex items-center gap-1'>
                      <Button
                        type='button'
                        size='sm'
                        variant={active ? 'default' : 'outline'}
                        onClick={() => setSelectedPublicationId(publication.id)}
                      >
                        {active ? t('Selected') : t('Select')}
                      </Button>
                      <Button
                        type='button'
                        size='sm'
                        variant='ghost'
                        onClick={() => {
                          setSelectedPublicationId(publication.id)
                          setDetailOpen(true)
                        }}
                      >
                        <Eye className='size-4' />
                        {t('Detail')}
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Code Publication')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-6'>
          <Card>
            <CardHeader>
              <CardTitle>{t('Publication List')}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-3'>
              {listContent}
              {totalCount > 0 ? (
                <div className='flex items-center justify-between pt-2'>
                  <span className='text-muted-foreground text-xs'>
                    {t('Showing {{count}} of {{total}}', {
                      count: publications.length,
                      total: totalCount,
                    })}
                  </span>
                  <div className='flex items-center gap-2'>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={currentPage <= 1}
                      onClick={() =>
                        setCurrentPage((page) => Math.max(1, page - 1))
                      }
                    >
                      {t('Previous')}
                    </Button>
                    <span className='text-muted-foreground text-xs'>
                      {currentPage} / {totalPages}
                    </span>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={currentPage >= totalPages}
                      onClick={() =>
                        setCurrentPage((page) => Math.min(totalPages, page + 1))
                      }
                    >
                      {t('Next')}
                    </Button>
                  </div>
                </div>
              ) : null}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t('Publication Action')}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-4'>
              <div className='text-muted-foreground text-sm'>
                {selectedPublication
                  ? t('Selected publication #{{id}}', {
                      id: selectedPublication.id,
                    })
                  : t('Select a publication from the list first')}
              </div>

              <div className='grid gap-3 sm:grid-cols-2'>
                <div className='space-y-2'>
                  <Label>{t('Action')}</Label>
                  <Select
                    value={actionForm.action}
                    onValueChange={(value) =>
                      setActionForm((prev) => ({
                        ...prev,
                        action: (value || 'reissue') as ActionType,
                      }))
                    }
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='reissue'>{t('Reissue')}</SelectItem>
                      <SelectItem value='revoke'>{t('Revoke')}</SelectItem>
                      <SelectItem value='rollback'>{t('Rollback')}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <div className='space-y-2'>
                  <Label htmlFor='delivery_channel'>
                    {t('Delivery Channel')}
                  </Label>
                  <Input
                    id='delivery_channel'
                    value={actionForm.delivery_channel}
                    onChange={(event) =>
                      setActionForm((prev) => ({
                        ...prev,
                        delivery_channel: event.target.value,
                      }))
                    }
                    placeholder={t('Optional delivery channel')}
                  />
                </div>
              </div>

              {actionForm.action === 'revoke' ? (
                <div className='space-y-2'>
                  <Label htmlFor='revoke_reason'>{t('Revoke Reason')}</Label>
                  <Input
                    id='revoke_reason'
                    value={actionForm.revoke_reason}
                    onChange={(event) =>
                      setActionForm((prev) => ({
                        ...prev,
                        revoke_reason: event.target.value,
                      }))
                    }
                    placeholder={t('Required for revoke action')}
                  />
                </div>
              ) : null}

              <div className='space-y-2'>
                <Label htmlFor='notes'>{t('Notes')}</Label>
                <Textarea
                  id='notes'
                  value={actionForm.notes}
                  onChange={(event) =>
                    setActionForm((prev) => ({
                      ...prev,
                      notes: event.target.value,
                    }))
                  }
                  placeholder={t('Optional notes')}
                  rows={3}
                />
              </div>

              <Button
                type='button'
                onClick={() => actionMutation.mutate()}
                disabled={!selectedPublicationId || actionMutation.isPending}
              >
                {actionMutation.isPending
                  ? t('Applying...')
                  : t('Apply Action')}
              </Button>
            </CardContent>
          </Card>
        </div>
      </SectionPageLayout.Content>

      <Dialog
        open={detailOpen}
        onOpenChange={setDetailOpen}
        title={t('Publication Detail')}
        description={t(
          'Deliveries and operation logs for selected publication'
        )}
        contentClassName='max-h-[90vh] sm:max-w-4xl'
      >
        {detailContent}
      </Dialog>
    </SectionPageLayout>
  )
}
