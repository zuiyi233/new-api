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
import { Gift, Trophy } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Card, CardContent } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { LotteryPage } from '@/features/local-ext/lottery'
import { getLotteryStatus } from '@/features/local-ext/lottery/api'
import { useStatus } from '@/hooks/use-status'

import { CheckinCalendarCard } from './checkin-calendar-card'

interface WelfareProps {
  defaultTab?: 'checkin' | 'lottery'
}

function resolvePreferredTab(
  preferred: 'checkin' | 'lottery',
  checkinEnabled: boolean,
  lotteryEnabled: boolean
): 'checkin' | 'lottery' {
  if (preferred === 'lottery') {
    return lotteryEnabled ? 'lottery' : 'checkin'
  }
  return checkinEnabled ? 'checkin' : 'lottery'
}

function resolveActiveTab(
  selectedTab: 'checkin' | 'lottery' | null,
  preferredTab: 'checkin' | 'lottery',
  checkinEnabled: boolean,
  lotteryEnabled: boolean
): 'checkin' | 'lottery' {
  if (selectedTab === 'checkin' && checkinEnabled) return 'checkin'
  if (selectedTab === 'lottery' && lotteryEnabled) return 'lottery'
  return resolvePreferredTab(preferredTab, checkinEnabled, lotteryEnabled)
}

export function Welfare({ defaultTab = 'checkin' }: WelfareProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { data: lotteryStatusResponse } = useQuery({
    queryKey: ['lottery-status'],
    queryFn: getLotteryStatus,
    staleTime: 15000,
    retry: false,
    meta: { errorToast: false },
  })

  const statusData = status as Record<string, unknown> | null
  const checkinEnabled = statusData?.checkin_enabled === true
  const lotteryEnabled =
    lotteryStatusResponse?.success === true &&
    lotteryStatusResponse.data?.enabled !== false
  const turnstileSiteKey =
    typeof statusData?.turnstile_site_key === 'string'
      ? statusData.turnstile_site_key
      : ''
  const turnstileEnabled =
    statusData?.turnstile_check === true && turnstileSiteKey !== ''

  const [selectedTab, setSelectedTab] = useState<'checkin' | 'lottery' | null>(
    null
  )

  const canShowCheckinTab = checkinEnabled
  const canShowLotteryTab = lotteryEnabled
  const activeTab = resolveActiveTab(
    selectedTab,
    defaultTab,
    canShowCheckinTab,
    canShowLotteryTab
  )

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Welfare Activities')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <p className='text-muted-foreground mb-4 text-sm'>
          {t(
            'Complete daily check-ins and lottery draws to claim your rewards.'
          )}
        </p>
        <Tabs
          value={activeTab}
          onValueChange={(value) =>
            setSelectedTab(value as 'checkin' | 'lottery')
          }
        >
          <TabsList className='bg-muted/40 mb-4 h-auto w-full justify-start gap-1 p-1'>
            {canShowCheckinTab && (
              <TabsTrigger value='checkin' className='gap-1.5'>
                <Gift className='h-4 w-4' />
                {t('Daily Check-in')}
              </TabsTrigger>
            )}
            {canShowLotteryTab && (
              <TabsTrigger value='lottery' className='gap-1.5'>
                <Trophy className='h-4 w-4' />
                {t('Lottery')}
              </TabsTrigger>
            )}
          </TabsList>

          {canShowCheckinTab ? (
            <TabsContent value='checkin' className='mt-0'>
              <CheckinCalendarCard
                checkinEnabled
                turnstileEnabled={turnstileEnabled}
                turnstileSiteKey={turnstileSiteKey}
              />
            </TabsContent>
          ) : null}

          {canShowLotteryTab ? (
            <TabsContent value='lottery' className='mt-0'>
              <LotteryPage
                turnstileEnabled={turnstileEnabled}
                turnstileSiteKey={turnstileSiteKey}
              />
            </TabsContent>
          ) : null}
        </Tabs>

        {!checkinEnabled && !lotteryEnabled ? (
          <Card>
            <CardContent className='p-8 text-center'>
              <p className='text-muted-foreground text-sm'>
                {t('Welfare activities are currently unavailable.')}
              </p>
            </CardContent>
          </Card>
        ) : null}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
