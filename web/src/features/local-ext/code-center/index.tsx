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
import { History } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { createServerError } from '@/lib/server-error-message'

import { getCodeCenterStats } from './api'
import { OperationHistoryDialog } from './components/operation-history-dialog'

type StatItem = {
  label: string
  value: number
}

function StatGrid(props: { items: StatItem[]; isLoading: boolean }) {
  return (
    <div className='grid gap-4 md:grid-cols-3 lg:grid-cols-5'>
      {props.items.map((item) => (
        <Card key={item.label}>
          <CardHeader className='pb-2'>
            <CardTitle className='text-muted-foreground text-sm font-medium'>
              {item.label}
            </CardTitle>
          </CardHeader>
          <CardContent>
            {props.isLoading ? (
              <Skeleton className='h-8 w-20' />
            ) : (
              <div className='text-2xl font-bold'>{item.value}</div>
            )}
          </CardContent>
        </Card>
      ))}
    </div>
  )
}

export function CodeCenter() {
  const { t } = useTranslation()
  const [historyOpen, setHistoryOpen] = useState(false)
  const [historyCodeType, setHistoryCodeType] = useState('registration_code')

  const { data, isLoading } = useQuery({
    queryKey: ['local-ext', 'code-center-stats'],
    queryFn: async () => {
      const result = await getCodeCenterStats()
      if (!result.success) {
        throw createServerError(result, t('Failed to load code center stats'))
      }
      return result.data
    },
  })

  const openHistory = (codeType: string) => {
    setHistoryCodeType(codeType)
    setHistoryOpen(true)
  }

  const regStats = data?.registration_codes
  const subStats = data?.subscription_codes
  const redemptionStats = data?.redemptions
  const claimStats = data?.order_claims
  const publicationStats = data?.publications

  const codeStatsItems = (
    stats:
      | {
          total: number
          enabled: number
          disabled: number
          used: number
          expired: number
        }
      | undefined
  ): StatItem[] => [
    { label: t('Total'), value: stats?.total || 0 },
    { label: t('Enabled'), value: stats?.enabled || 0 },
    { label: t('Disabled'), value: stats?.disabled || 0 },
    { label: t('Used'), value: stats?.used || 0 },
    { label: t('Expired'), value: stats?.expired || 0 },
  ]

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Code Center')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-8'>
          <section>
            <div className='mb-4 flex items-center justify-between'>
              <h3 className='text-lg font-semibold'>
                {t('Registration Codes')}
              </h3>
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => openHistory('registration_code')}
              >
                <History className='mr-1 h-4 w-4' />
                {t('Operation History')}
              </Button>
            </div>
            <StatGrid items={codeStatsItems(regStats)} isLoading={isLoading} />
          </section>

          <section>
            <div className='mb-4 flex items-center justify-between'>
              <h3 className='text-lg font-semibold'>
                {t('Subscription Codes')}
              </h3>
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => openHistory('subscription_code')}
              >
                <History className='mr-1 h-4 w-4' />
                {t('Operation History')}
              </Button>
            </div>
            <StatGrid items={codeStatsItems(subStats)} isLoading={isLoading} />
          </section>

          <section>
            <div className='mb-4 flex items-center justify-between'>
              <h3 className='text-lg font-semibold'>{t('Redemption Codes')}</h3>
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => openHistory('redemption')}
              >
                <History className='mr-1 h-4 w-4' />
                {t('Operation History')}
              </Button>
            </div>
            <StatGrid
              items={codeStatsItems(redemptionStats)}
              isLoading={isLoading}
            />
          </section>

          <section>
            <h3 className='mb-4 text-lg font-semibold'>
              {t('Order Claims')}
            </h3>
            <StatGrid
              items={[
                { label: t('Total'), value: claimStats?.total || 0 },
                {
                  label: t('Pending Review'),
                  value: claimStats?.pending_review || 0,
                },
                { label: t('Approved'), value: claimStats?.approved || 0 },
                { label: t('Rejected'), value: claimStats?.rejected || 0 },
              ]}
              isLoading={isLoading}
            />
          </section>

          <section>
            <h3 className='mb-4 text-lg font-semibold'>{t('Publications')}</h3>
            <StatGrid
              items={[
                { label: t('Total'), value: publicationStats?.total || 0 },
                {
                  label: t('Pending Delivery'),
                  value: publicationStats?.pending_delivery || 0,
                },
                {
                  label: t('Published'),
                  value: publicationStats?.published || 0,
                },
                {
                  label: t('Delivered'),
                  value: publicationStats?.delivered || 0,
                },
                { label: t('Claimed'), value: publicationStats?.claimed || 0 },
                { label: t('Used'), value: publicationStats?.used || 0 },
                {
                  label: t('Revoked'),
                  value: publicationStats?.revoked || 0,
                },
              ]}
              isLoading={isLoading}
            />
          </section>
        </div>
      </SectionPageLayout.Content>

      <OperationHistoryDialog
        key={`${historyCodeType}-${historyOpen ? 'open' : 'closed'}`}
        open={historyOpen}
        onOpenChange={setHistoryOpen}
        codeType={historyCodeType}
      />
    </SectionPageLayout>
  )
}
