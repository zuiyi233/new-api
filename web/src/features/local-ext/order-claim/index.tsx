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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { SectionPageLayout } from '@/components/layout'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Turnstile } from '@/components/turnstile'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { useTurnstile } from '@/features/auth'
import { formatTimestampToDate } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'

import { claimOrder, getMyClaims } from './api'
import type { OrderClaim } from './types'

type ClaimFormValues = {
  source_platform: string
  external_order_no: string
  buyer_contact: string
  claimed_product: string
  proof_images_text?: string
  claim_note?: string
}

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

function splitProofImages(value?: string): string[] {
  return String(value || '')
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)
}

export function OrderClaim() {
  const { t } = useTranslation()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const {
    isTurnstileEnabled,
    turnstileWidgetKey,
    turnstileProps,
    consumeTurnstileToken,
  } = useTurnstile()

  const claimFormSchema = useMemo(
    () =>
      z.object({
        source_platform: z
          .string()
          .min(1, t('Source platform is required')),
        external_order_no: z
          .string()
          .min(1, t('External order number is required')),
        buyer_contact: z.string().min(1, t('Buyer contact is required')),
        claimed_product: z.string().min(1, t('Claimed product is required')),
        proof_images_text: z.string().optional(),
        claim_note: z.string().optional(),
      }),
    [t]
  )

  const form = useForm<ClaimFormValues>({
    resolver: zodResolver(claimFormSchema),
    defaultValues: {
      source_platform: '',
      external_order_no: '',
      buyer_contact: '',
      claimed_product: '',
      proof_images_text: '',
      claim_note: '',
    },
  })

  const { data: claimsData, refetch } = useQuery({
    queryKey: ['local-ext', 'my-order-claims'],
    queryFn: async () => {
      const result = await getMyClaims({ page_size: 50 })
      if (!result.success) {
        throw createServerError(result, t('Failed to load claims'))
      }
      return result.data
    },
  })

  const onSubmit = async (data: ClaimFormValues) => {
    const turnstileToken = consumeTurnstileToken()
    if (turnstileToken === null) {
      return
    }
    setIsSubmitting(true)
    try {
      const result = await claimOrder({
        source_platform: data.source_platform.trim(),
        external_order_no: data.external_order_no.trim(),
        buyer_contact: data.buyer_contact.trim(),
        claimed_product: data.claimed_product.trim(),
        proof_images: splitProofImages(data.proof_images_text),
        claim_note: data.claim_note?.trim() || '',
        turnstile: turnstileToken || undefined,
      })
      if (!result.success) {
        toast.error(result.message || t('Failed to submit claim'))
        return
      }
      toast.success(
        result.message || t('Order claim submitted successfully!')
      )
      form.reset()
      await refetch()
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('Failed to submit claim')
      )
    } finally {
      setIsSubmitting(false)
    }
  }

  const claims: OrderClaim[] = claimsData?.items ?? []

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Order Claim')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-8'>
          <Card>
            <CardHeader>
              <CardTitle>{t('Claim Code')}</CardTitle>
            </CardHeader>
            <CardContent>
              <Form {...form}>
                <form
                  onSubmit={form.handleSubmit(onSubmit)}
                  className='space-y-4'
                >
                  <FormField
                    control={form.control}
                    name='source_platform'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Source Platform')}</FormLabel>
                        <FormControl>
                          <Input
                            placeholder={t('Enter source platform')}
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='external_order_no'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('External Order Number')}</FormLabel>
                        <FormControl>
                          <Input
                            placeholder={t('Enter external order number')}
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='buyer_contact'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Buyer Contact')}</FormLabel>
                        <FormControl>
                          <Input
                            placeholder={t('Enter buyer contact')}
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='claimed_product'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Claimed Product')}</FormLabel>
                        <FormControl>
                          <Input
                            placeholder={t('Enter claimed product')}
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='claim_note'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Claim Note')}</FormLabel>
                        <FormControl>
                          <Textarea
                            placeholder={t('Optional claim note')}
                            rows={3}
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='proof_images_text'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Proof Image URLs')}</FormLabel>
                        <FormControl>
                          <Textarea
                            placeholder={t('One URL per line')}
                            rows={4}
                            {...field}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  {isTurnstileEnabled ? (
                    <div className='flex justify-center py-2'>
                      <Turnstile
                        key={turnstileWidgetKey}
                        {...turnstileProps}
                      />
                    </div>
                  ) : null}

                  <Button type='submit' disabled={isSubmitting}>
                    {isSubmitting ? t('Submitting...') : t('Submit Claim')}
                  </Button>
                </form>
              </Form>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t('My Claims')}</CardTitle>
            </CardHeader>
            <CardContent>
              {claims.length === 0 ? (
                <p className='text-muted-foreground text-sm'>
                  {t('No claims yet.')}
                </p>
              ) : (
                <div className='space-y-2'>
                  {claims.map((claim) => (
                    <div
                      key={claim.id}
                      className='space-y-2 rounded-md border p-3'
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <p className='font-medium'>
                          #{claim.id} · {claim.external_order_no}
                        </p>
                        <StatusBadge
                          label={t(
                            getClaimStatusLabelKey(claim.claim_status)
                          )}
                          variant={getClaimStatusVariant(claim.claim_status)}
                          copyable={false}
                        />
                      </div>
                      <div className='grid gap-1 text-xs'>
                        <p className='text-muted-foreground text-xs'>
                          {claim.source_platform} - {claim.claimed_product}
                        </p>
                        <p className='text-muted-foreground text-xs'>
                          {t('Grant Type')}:{' '}
                          {t(getGrantTypeLabelKey(claim.grant_type))}
                        </p>
                        <p className='text-muted-foreground text-xs'>
                          {t('Review Note')}: {claim.review_note || '-'}
                        </p>
                        {Array.isArray(claim.proof_images) &&
                        claim.proof_images.length > 0 ? (
                          <div className='flex flex-wrap gap-2'>
                            {claim.proof_images.map((url, index) => (
                              <a
                                key={url}
                                className='text-primary text-xs underline'
                                href={url}
                                target='_blank'
                                rel='noreferrer'
                              >
                                {t('Proof {{index}}', { index: index + 1 })}
                              </a>
                            ))}
                          </div>
                        ) : null}
                      </div>
                      <div className='text-right text-xs'>
                        <p className='font-mono text-sm'>
                          {claim.granted_code || '-'}
                        </p>
                        <p className='text-muted-foreground text-xs'>
                          {formatTimestampToDate(claim.created_at)}
                        </p>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
