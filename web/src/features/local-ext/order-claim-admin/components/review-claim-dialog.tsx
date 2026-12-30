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
import { useMutation, useQuery } from '@tanstack/react-query'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import { Dialog } from '@/components/dialog'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import {
  getAdminSubscriptionPlans,
  getClaimById,
  reviewClaim,
} from '../api'
import type {
  OrderClaimAction,
  OrderClaimGrantType,
  ReviewClaimPayload,
} from '../types'

type ReviewFormState = {
  action: OrderClaimAction
  review_note: string
  grant_type: OrderClaimGrantType
  plan_id: string
  quota: string
  expires_at?: Date
  max_uses: string
  grant_name: string
  grant_note: string
}

const DEFAULT_REVIEW_FORM: ReviewFormState = {
  action: 'approve',
  review_note: '',
  grant_type: 'subscription',
  plan_id: '',
  quota: '500000',
  expires_at: undefined,
  max_uses: '1',
  grant_name: '',
  grant_note: '',
}

const SKELETON_KEYS = [
  'claim-detail-skeleton-1',
  'claim-detail-skeleton-2',
  'claim-detail-skeleton-3',
  'claim-detail-skeleton-4',
  'claim-detail-skeleton-5',
]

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

function parsePositiveInt(value: string): number {
  const parsed = Number(value)
  if (!Number.isFinite(parsed) || parsed <= 0) return 0
  return Math.floor(parsed)
}

function dateToTimestamp(value?: Date): number {
  if (!value) return 0
  const time = value.getTime()
  if (Number.isNaN(time)) return 0
  return Math.floor(time / 1000)
}

function buildReviewPayload(values: ReviewFormState): ReviewClaimPayload {
  const payload: ReviewClaimPayload = {
    action: values.action,
    review_note: values.review_note.trim(),
  }

  if (values.action === 'reject') {
    payload.grant_type = ''
    return payload
  }

  payload.grant_type = values.grant_type
  payload.plan_id = parsePositiveInt(values.plan_id)
  payload.quota = parsePositiveInt(values.quota)
  payload.expires_at = dateToTimestamp(values.expires_at)
  payload.max_uses =
    values.max_uses === ''
      ? 0
      : Math.max(0, Math.floor(Number(values.max_uses) || 0))
  payload.grant_name = values.grant_name.trim()
  payload.grant_note = values.grant_note.trim()
  return payload
}

type ReviewClaimDialogProps = {
  open: boolean
  claimId: number | null
  onOpenChange: (open: boolean) => void
  onReviewed: () => void
}

export function ReviewClaimDialog(props: ReviewClaimDialogProps) {
  const { t } = useTranslation()
  const [reviewForm, setReviewForm] =
    useState<ReviewFormState>(DEFAULT_REVIEW_FORM)

  const { data: claimDetail, isFetching: claimDetailLoading } = useQuery({
    queryKey: ['local-ext', 'order-claim-admin-detail', props.claimId],
    queryFn: async () => {
      if (!props.claimId) return null
      const res = await getClaimById(props.claimId)
      if (!res.success) {
        throw createServerError(res, t('Failed to load order claim'))
      }
      return res.data || null
    },
    enabled: props.open && props.claimId != null,
  })

  const { data: planResp } = useQuery({
    queryKey: ['local-ext', 'subscription-admin-plans'],
    queryFn: async () => {
      const res = await getAdminSubscriptionPlans()
      if (!res.success) {
        throw createServerError(res, t('Failed to load subscription plans'))
      }
      return res.data ?? []
    },
    enabled: props.open,
  })

  const plans = planResp ?? []
  const currentClaim = claimDetail
  const pendingReview = currentClaim?.claim_status === 'pending_review'

  const reviewMutation = useMutation({
    mutationFn: async () => {
      if (!props.claimId) {
        throw new Error(t('Invalid order claim ID'))
      }
      if (reviewForm.action === 'approve') {
        if (
          (reviewForm.grant_type === 'subscription' ||
            reviewForm.grant_type === 'subscription_code') &&
          parsePositiveInt(reviewForm.plan_id) <= 0
        ) {
          throw new Error(t('Please select a subscription plan'))
        }
        if (
          reviewForm.grant_type === 'redemption' &&
          parsePositiveInt(reviewForm.quota) <= 0
        ) {
          throw new Error(t('Redemption quota must be greater than 0'))
        }
      }
      const res = await reviewClaim(
        props.claimId,
        buildReviewPayload(reviewForm)
      )
      if (!res.success) {
        throw createServerError(res, t('Failed to submit review'))
      }
      return res
    },
    onSuccess: async (res) => {
      const resultMessage =
        res.data?.message || res.message || t('Review submitted')
      toast.success(resultMessage)

      const generatedCode = res.data?.generated_code
      if (generatedCode) {
        const copied = await copyToClipboard(generatedCode)
        if (copied) {
          toast.success(t('Generated code copied to clipboard'))
        } else {
          toast.error(t('Generated code copy failed'))
        }
      }

      props.onReviewed()
      props.onOpenChange(false)
    },
    onError: (error) => {
      handleServerError(error, t('Failed to submit review'))
    },
  })

  const handleCopyCode = async (code?: string) => {
    if (!code) return
    const copied = await copyToClipboard(code)
    if (copied) {
      toast.success(t('Copied'))
    } else {
      toast.error(t('Copy failed'))
    }
  }

  let body: ReactNode = null
  if (claimDetailLoading || !currentClaim) {
    body = (
      <div className='space-y-2'>
        {SKELETON_KEYS.map((key) => (
          <Skeleton key={key} className='h-9 w-full' />
        ))}
      </div>
    )
  } else {
    body = (
      <div className='space-y-4'>
        <div className='grid gap-3 rounded-md border p-3 text-sm sm:grid-cols-2'>
          <div>
            <span className='text-muted-foreground'>{t('Claim ID')}:</span>{' '}
            #{currentClaim.id}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Status')}:</span>{' '}
            <StatusBadge
              label={t(getClaimStatusLabelKey(currentClaim.claim_status))}
              variant={getClaimStatusVariant(currentClaim.claim_status)}
              copyable={false}
            />
          </div>
          <div>
            <span className='text-muted-foreground'>{t('User ID')}:</span>{' '}
            {currentClaim.user_id}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Reviewer ID')}:</span>{' '}
            {currentClaim.reviewer_id || '-'}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>
              {t('Source Platform')}:
            </span>{' '}
            {currentClaim.source_platform || '-'}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>
              {t('External Order No')}:
            </span>{' '}
            {currentClaim.external_order_no || '-'}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>
              {t('Claimed Product')}:
            </span>{' '}
            {currentClaim.claimed_product || '-'}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>
              {t('Buyer Contact')}:
            </span>{' '}
            {currentClaim.buyer_contact || '-'}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>{t('Claim Note')}:</span>{' '}
            {currentClaim.claim_note || '-'}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Created At')}:</span>{' '}
            {formatTimestampToDate(currentClaim.created_at)}
          </div>
          <div>
            <span className='text-muted-foreground'>{t('Reviewed At')}:</span>{' '}
            {currentClaim.reviewed_at
              ? formatTimestampToDate(currentClaim.reviewed_at)
              : '-'}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>{t('Review Note')}:</span>{' '}
            {currentClaim.review_note || '-'}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>
              {t('Proof Images')}:
            </span>
            <div className='mt-1 flex flex-wrap gap-2'>
              {(currentClaim.proof_images || []).length === 0 ? (
                <span>-</span>
              ) : (
                currentClaim.proof_images?.map((url, index) => (
                  <Button
                    key={url}
                    type='button'
                    size='sm'
                    variant='outline'
                    onClick={() =>
                      window.open(url, '_blank', 'noopener,noreferrer')
                    }
                  >
                    {t('Proof {{index}}', { index: index + 1 })}
                  </Button>
                ))
              )}
            </div>
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>{t('Grant Type')}:</span>{' '}
            {t(getGrantTypeLabelKey(currentClaim.grant_type))}
          </div>
          <div className='sm:col-span-2'>
            <span className='text-muted-foreground'>
              {t('Granted Code')}:
            </span>{' '}
            {currentClaim.granted_code ? (
              <button
                type='button'
                className='font-mono hover:underline'
                onClick={() => {
                  void handleCopyCode(currentClaim.granted_code)
                }}
              >
                {currentClaim.granted_code}
              </button>
            ) : (
              '-'
            )}
          </div>
        </div>

        {pendingReview ? (
          <div className='space-y-4 rounded-md border p-3'>
            <div className='space-y-2'>
              <Label>{t('Action')}</Label>
              <RadioGroup
                value={reviewForm.action}
                onValueChange={(value) =>
                  setReviewForm((prev) => ({
                    ...prev,
                    action: value as OrderClaimAction,
                  }))
                }
                className='grid grid-cols-2 gap-2'
              >
                <label className='flex items-center gap-2 rounded-md border p-2 text-sm'>
                  <RadioGroupItem value='approve' />
                  <span>{t('Approve')}</span>
                </label>
                <label className='flex items-center gap-2 rounded-md border p-2 text-sm'>
                  <RadioGroupItem value='reject' />
                  <span>{t('Reject')}</span>
                </label>
              </RadioGroup>
            </div>

            <div className='space-y-2'>
              <Label htmlFor='review_note'>{t('Review Note')}</Label>
              <Textarea
                id='review_note'
                value={reviewForm.review_note}
                onChange={(event) =>
                  setReviewForm((prev) => ({
                    ...prev,
                    review_note: event.target.value,
                  }))
                }
                placeholder={t('Optional review note')}
                rows={3}
              />
            </div>

            {reviewForm.action === 'approve' ? (
              <>
                <div className='space-y-2'>
                  <Label>{t('Grant Type')}</Label>
                  <RadioGroup
                    value={reviewForm.grant_type}
                    onValueChange={(value) =>
                      setReviewForm((prev) => ({
                        ...prev,
                        grant_type: value as OrderClaimGrantType,
                      }))
                    }
                    className='grid gap-2 sm:grid-cols-2'
                  >
                    <label className='flex items-center gap-2 rounded-md border p-2 text-sm'>
                      <RadioGroupItem value='subscription' />
                      <span>{t('Subscription')}</span>
                    </label>
                    <label className='flex items-center gap-2 rounded-md border p-2 text-sm'>
                      <RadioGroupItem value='subscription_code' />
                      <span>{t('Subscription Code')}</span>
                    </label>
                    <label className='flex items-center gap-2 rounded-md border p-2 text-sm'>
                      <RadioGroupItem value='registration_code' />
                      <span>{t('Registration Code')}</span>
                    </label>
                    <label className='flex items-center gap-2 rounded-md border p-2 text-sm'>
                      <RadioGroupItem value='redemption' />
                      <span>{t('Redemption')}</span>
                    </label>
                  </RadioGroup>
                </div>

                {reviewForm.grant_type === 'subscription' ||
                reviewForm.grant_type === 'subscription_code' ? (
                  <div className='space-y-2'>
                    <Label htmlFor='plan_id'>{t('Plan')}</Label>
                    <Select
                      value={reviewForm.plan_id}
                      onValueChange={(value) =>
                        setReviewForm((prev) => ({
                          ...prev,
                          plan_id: value ?? '',
                        }))
                      }
                    >
                      <SelectTrigger id='plan_id'>
                        <SelectValue placeholder={t('Select plan')} />
                      </SelectTrigger>
                      <SelectContent>
                        {plans.map((item) => (
                          <SelectItem
                            key={item.plan.id}
                            value={String(item.plan.id)}
                          >
                            #{item.plan.id} ·{' '}
                            {item.plan.title || t('Untitled Plan')}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                ) : null}

                {reviewForm.grant_type === 'redemption' ? (
                  <div className='space-y-2'>
                    <Label htmlFor='quota'>{t('Quota')}</Label>
                    <Input
                      id='quota'
                      type='number'
                      min={1}
                      value={reviewForm.quota}
                      onChange={(event) =>
                        setReviewForm((prev) => ({
                          ...prev,
                          quota: event.target.value,
                        }))
                      }
                    />
                  </div>
                ) : null}

                {reviewForm.grant_type === 'subscription_code' ||
                reviewForm.grant_type === 'registration_code' ? (
                  <div className='space-y-2'>
                    <Label htmlFor='max_uses'>{t('Max Uses')}</Label>
                    <Input
                      id='max_uses'
                      type='number'
                      min={0}
                      value={reviewForm.max_uses}
                      onChange={(event) =>
                        setReviewForm((prev) => ({
                          ...prev,
                          max_uses: event.target.value,
                        }))
                      }
                    />
                  </div>
                ) : null}

                <div className='grid gap-3 sm:grid-cols-2'>
                  <div className='space-y-2'>
                    <Label htmlFor='grant_name'>{t('Grant Name')}</Label>
                    <Input
                      id='grant_name'
                      value={reviewForm.grant_name}
                      onChange={(event) =>
                        setReviewForm((prev) => ({
                          ...prev,
                          grant_name: event.target.value,
                        }))
                      }
                      placeholder={t('Optional grant name')}
                    />
                  </div>
                  <div className='space-y-2'>
                    <Label htmlFor='expires_at'>{t('Expires At')}</Label>
                    <DateTimePicker
                      value={reviewForm.expires_at}
                      onChange={(date) =>
                        setReviewForm((prev) => ({
                          ...prev,
                          expires_at: date,
                        }))
                      }
                      placeholder={t('Select expiration date')}
                    />
                  </div>
                </div>

                <div className='space-y-2'>
                  <Label htmlFor='grant_note'>{t('Grant Note')}</Label>
                  <Textarea
                    id='grant_note'
                    value={reviewForm.grant_note}
                    onChange={(event) =>
                      setReviewForm((prev) => ({
                        ...prev,
                        grant_note: event.target.value,
                      }))
                    }
                    placeholder={t('Optional grant note')}
                    rows={3}
                  />
                </div>
              </>
            ) : null}
          </div>
        ) : null}
      </div>
    )
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={pendingReview ? t('Review Order Claim') : t('View Order Claim')}
      description={t('Claim details, proof references, and review action form')}
      contentClassName='max-h-[90vh] sm:max-w-2xl'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Close')}
          </Button>
          {pendingReview ? (
            <Button
              type='button'
              onClick={() => reviewMutation.mutate()}
              disabled={reviewMutation.isPending}
            >
              {reviewMutation.isPending
                ? t('Submitting...')
                : t('Submit Review')}
            </Button>
          ) : null}
        </>
      }
    >
      {body}
    </Dialog>
  )
}
