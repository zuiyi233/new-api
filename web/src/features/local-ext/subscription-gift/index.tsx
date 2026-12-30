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
import { RefreshCw, Save } from 'lucide-react'
import { type ReactNode, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import {
  getSubscriptionPlanExts,
  updateSubscriptionPlanGiftQuota,
} from './api'
import type { SubscriptionPlanExtView } from './types'

const MAX_GIFT_QUOTA_AMOUNT = 9999.999999

const SKELETON_KEYS = [
  'gift-quota-skeleton-1',
  'gift-quota-skeleton-2',
  'gift-quota-skeleton-3',
  'gift-quota-skeleton-4',
  'gift-quota-skeleton-5',
]

function PlanGiftQuotaRow(props: {
  row: SubscriptionPlanExtView
  onSaved: () => void
}) {
  const { t } = useTranslation()
  const [value, setValue] = useState(String(props.row.gift_quota_amount ?? 0))

  const mutation = useMutation({
    mutationFn: async (amount: number) => {
      const result = await updateSubscriptionPlanGiftQuota(
        props.row.plan_id,
        amount
      )
      if (!result.success) {
        throw createServerError(result, t('Failed to save gift quota'))
      }
      return result.data
    },
    onSuccess: () => {
      toast.success(t('Gift quota saved'))
      props.onSaved()
    },
    onError: (error) => {
      handleServerError(error, t('Failed to save gift quota'))
    },
  })

  const handleSave = () => {
    const trimmed = value.trim()
    if (!trimmed) {
      toast.error(t('Please enter a gift quota amount'))
      return
    }
    const amount = Number(trimmed)
    if (!Number.isFinite(amount)) {
      toast.error(t('Gift quota amount must be a finite number'))
      return
    }
    if (amount < 0) {
      toast.error(t('Gift quota amount cannot be negative'))
      return
    }
    if (amount > MAX_GIFT_QUOTA_AMOUNT) {
      toast.error(t('Gift quota amount cannot exceed 9999.999999'))
      return
    }
    mutation.mutate(amount)
  }

  const parsedValue = Number(value.trim())
  const isUnchanged =
    value.trim() !== '' &&
    Number.isFinite(parsedValue) &&
    parsedValue === props.row.gift_quota_amount

  return (
    <TableRow>
      <TableCell>#{props.row.plan_id}</TableCell>
      <TableCell className='font-medium'>
        {props.row.plan_title || t('Untitled Plan')}
      </TableCell>
      <TableCell>
        <div className='flex items-center gap-2'>
          <Input
            type='number'
            min={0}
            max={MAX_GIFT_QUOTA_AMOUNT}
            step={0.000001}
            value={value}
            onChange={(event) => setValue(event.target.value)}
            className='w-40'
            aria-label={t('Gift Quota Amount')}
          />
          <Button
            type='button'
            size='sm'
            onClick={handleSave}
            disabled={mutation.isPending || isUnchanged}
          >
            <Save className='mr-1 h-3.5 w-3.5' />
            {mutation.isPending ? t('Saving...') : t('Save')}
          </Button>
        </div>
      </TableCell>
      <TableCell>
        {props.row.updated_at
          ? formatTimestampToDate(props.row.updated_at)
          : '-'}
      </TableCell>
    </TableRow>
  )
}

export function SubscriptionPlansExt() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const { data, isLoading, isFetching, refetch } = useQuery({
    queryKey: ['local-ext', 'subscription-plans-ext'],
    queryFn: async () => {
      const result = await getSubscriptionPlanExts()
      if (!result.success) {
        throw createServerError(result, t('Failed to load subscription plans'))
      }
      return result.data ?? []
    },
  })

  const plans = data ?? []

  const handleSaved = () => {
    void queryClient.invalidateQueries({
      queryKey: ['local-ext', 'subscription-plans-ext'],
    })
  }

  let content: ReactNode
  if (isLoading) {
    content = (
      <div className='space-y-2'>
        {SKELETON_KEYS.map((key) => (
          <Skeleton key={key} className='h-10 w-full' />
        ))}
      </div>
    )
  } else if (plans.length === 0) {
    content = (
      <p className='text-muted-foreground py-8 text-center text-sm'>
        {t('No subscription plans found')}
      </p>
    )
  } else {
    content = (
      <div className='overflow-x-auto rounded-md border'>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('Plan ID')}</TableHead>
              <TableHead>{t('Plan')}</TableHead>
              <TableHead>{t('Gift Quota Amount')}</TableHead>
              <TableHead>{t('Updated At')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {plans.map((plan) => (
              <PlanGiftQuotaRow
                key={`${plan.plan_id}-${plan.gift_quota_amount}-${plan.updated_at}`}
                row={plan}
                onSaved={handleSaved}
              />
            ))}
          </TableBody>
        </Table>
      </div>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Subscription Gift Quota')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => {
            void refetch()
          }}
          disabled={isFetching}
        >
          <RefreshCw className='mr-1 h-3.5 w-3.5' />
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <Card>
          <CardHeader>
            <CardTitle>{t('Subscription Plans')}</CardTitle>
            <CardDescription>
              {t(
                'Configure the gift quota amount credited to each new subscription for a plan. Set 0 to disable.'
              )}
            </CardDescription>
          </CardHeader>
          <CardContent>{content}</CardContent>
        </Card>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
