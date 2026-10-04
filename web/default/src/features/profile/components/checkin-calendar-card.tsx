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
import { useEffect, useState, useMemo, useCallback } from 'react'
import { useQuery } from '@tanstack/react-query'
import { toIntlLocale } from '@/i18n/languages'
import {
  CalendarDays,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  CircleDot,
  Flame,
  Info,
  RotateCcw,
  Sparkles,
  Trophy,
  Wallet,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatQuotaWithCurrency } from '@/lib/currency'
import dayjs from '@/lib/dayjs'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  TooltipProvider,
} from '@/components/ui/tooltip'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { Turnstile } from '@/components/turnstile'
import { getCheckinStatus, performCheckin, performMakeupCheckin } from '../api'
import type { CheckinMilestoneRule, CheckinRecord } from '../types'

interface CheckinCalendarCardProps {
  checkinEnabled: boolean
  turnstileEnabled: boolean
  turnstileSiteKey: string
}

export function CheckinCalendarCard({
  checkinEnabled,
  turnstileEnabled,
  turnstileSiteKey,
}: CheckinCalendarCardProps) {
  const { t, i18n } = useTranslation()
  const [currentMonth, setCurrentMonth] = useState(() => {
    const now = new Date()
    return new Date(now.getFullYear(), now.getMonth(), 1)
  })
  const [checkinLoading, setCheckinLoading] = useState(false)
  const [makeupLoadingDate, setMakeupLoadingDate] = useState<string | null>(
    null
  )
  const [turnstileModalVisible, setTurnstileModalVisible] = useState(false)
  const [turnstileWidgetKey, setTurnstileWidgetKey] = useState(0)
  const [collapsed, setCollapsed] = useState<boolean>(false)
  const [todayString, setTodayString] = useState(() =>
    dayjs().format('YYYY-MM-DD')
  )
  const [makeupConfirmDate, setMakeupConfirmDate] = useState<string | null>(
    null
  )

  const currentMonthStr = useMemo(() => {
    const y = currentMonth.getFullYear()
    const m = String(currentMonth.getMonth() + 1).padStart(2, '0')
    return `${y}-${m}`
  }, [currentMonth])

  // Fetch checkin status
  /* eslint-disable @tanstack/query/exhaustive-deps */
  const {
    data: checkinData,
    isLoading,
    refetch,
  } = useQuery({
    queryKey: ['checkin-status', currentMonthStr],
    queryFn: async () => {
      const res = await getCheckinStatus(currentMonthStr)
      if (res.success && res.data) {
        return res.data
      }
      throw new Error(res.message || t('Failed to fetch checkin status'))
    },
    enabled: checkinEnabled,
    staleTime: 30000,
  })
  /* eslint-enable @tanstack/query/exhaustive-deps */

  const checkinRecordsMap = useMemo(() => {
    const map: Record<string, CheckinRecord> = {}
    const records = checkinData?.stats?.records || []
    records.forEach((record: CheckinRecord) => {
      map[record.checkin_date] = record
    })
    return map
  }, [checkinData?.stats?.records])

  const monthlyQuota = useMemo(() => {
    const records = checkinData?.stats?.records || []
    return records.reduce(
      (sum: number, record: CheckinRecord) => sum + (record.quota_awarded || 0),
      0
    )
  }, [checkinData?.stats?.records])

  useEffect(() => {
    const timer = window.setInterval(() => {
      const nextToday = dayjs().format('YYYY-MM-DD')
      setTodayString((current) => (current === nextToday ? current : nextToday))
    }, 60000)
    return () => window.clearInterval(timer)
  }, [])

  const checkedToday = checkinData?.stats?.checked_in_today === true
  const todayRecord = checkinRecordsMap[todayString]
  const todayAward = todayRecord?.quota_awarded
  const progress = checkinData?.progress
  const currentStreakDays = progress?.current_streak_days ?? 0
  const nextSoftPityPercent = Math.round(
    ((progress?.soft_pity_next_probability ?? 0) * 10000) / 100
  )
  const wheelUnlocked = progress?.wheel_unlocked === true
  const nextMilestoneDays = progress?.next_milestone_days ?? 0
  const wheelUnlockTarget = progress?.wheel_unlock_streak_days ?? 30
  const makeupStatus = checkinData?.makeup
  const makeupCards = makeupStatus?.available_cards ?? 0
  const upcomingMilestones = useMemo(() => {
    const milestoneRules = progress?.milestone_rules ?? []
    return milestoneRules.filter(
      (milestone: CheckinMilestoneRule) => milestone.days > currentStreakDays
    )
  }, [currentStreakDays, progress?.milestone_rules])
  const nextMilestoneRule =
    upcomingMilestones.find(
      (milestone: CheckinMilestoneRule) => milestone.days === nextMilestoneDays
    ) ?? null
  const laterMilestoneRules = nextMilestoneRule
    ? upcomingMilestones.filter(
        (milestone: CheckinMilestoneRule) =>
          milestone.days !== nextMilestoneRule.days
      )
    : upcomingMilestones

  const shouldTriggerTurnstile = useCallback(
    (message?: string) => {
      if (!turnstileEnabled) return false
      if (typeof message !== 'string') return true
      return message.includes('Turnstile')
    },
    [turnstileEnabled]
  )

  const doCheckin = useCallback(
    async (token?: string) => {
      setCheckinLoading(true)
      try {
        const res = await performCheckin(token)
        if (res.success && res.data) {
          const rewardMessage = `${t('Check-in successful! Received')} ${formatQuotaWithCurrency(res.data.quota_awarded)}`
          if (res.data.soft_pity_hit) {
            toast.success(
              `${rewardMessage} · ${t('Soft pity hit the top reward')}`
            )
          } else {
            toast.success(rewardMessage)
          }
          if (res.data.milestone_reward?.reward_quota) {
            toast.success(
              t(
                'Reached {{days}}-day streak milestone and received {{amount}}',
                {
                  days: res.data.milestone_reward.milestone_days,
                  amount: formatQuotaWithCurrency(
                    res.data.milestone_reward.reward_quota
                  ),
                }
              )
            )
          }
          if (res.data.wheel_unlocked_just_now) {
            toast.success(t('Lucky Wheel is now permanently unlocked'))
          }
          refetch()
          setTurnstileModalVisible(false)
        } else {
          if (!token && shouldTriggerTurnstile(res.message)) {
            if (!turnstileSiteKey) {
              toast.error(t('Turnstile is enabled but site key is empty.'))
              return
            }
            setTurnstileModalVisible(true)
            return
          }
          if (token && shouldTriggerTurnstile(res.message)) {
            setTurnstileWidgetKey((v) => v + 1)
          }
          toast.error(res.message || t('Check-in failed'))
        }
      } catch (_error) {
        toast.error(t('Check-in failed'))
      } finally {
        setCheckinLoading(false)
      }
    },
    [refetch, shouldTriggerTurnstile, t, turnstileSiteKey]
  )

  const handlePrevMonth = () => {
    setCurrentMonth(
      new Date(currentMonth.getFullYear(), currentMonth.getMonth() - 1, 1)
    )
  }

  const handleNextMonth = () => {
    setCurrentMonth(
      new Date(currentMonth.getFullYear(), currentMonth.getMonth() + 1, 1)
    )
  }

  const doMakeupCheckin = useCallback(
    async (date: string) => {
      setMakeupLoadingDate(date)
      try {
        const res = await performMakeupCheckin(date)
        if (res.success && res.data) {
          toast.success(
            t('Makeup check-in completed for {{date}}', {
              date,
            })
          )
          refetch()
        } else {
          toast.error(res.message || t('Makeup check-in failed'))
        }
      } catch {
        toast.error(t('Makeup check-in failed'))
      } finally {
        setMakeupLoadingDate(null)
      }
    },
    [refetch, t]
  )

  // Build calendar grid
  const calendarDays = useMemo(() => {
    const year = currentMonth.getFullYear()
    const month = currentMonth.getMonth()
    const firstDay = new Date(year, month, 1)
    const lastDay = new Date(year, month + 1, 0)
    const daysInMonth = lastDay.getDate()
    const startDayOfWeek = firstDay.getDay() // 0 = Sunday

    const days: Array<{ date: Date; isCurrentMonth: boolean }> = []

    // Fill leading empty days
    for (let i = 0; i < startDayOfWeek; i++) {
      const d = new Date(year, month, -startDayOfWeek + i + 1)
      days.push({ date: d, isCurrentMonth: false })
    }

    // Fill current month days
    for (let i = 1; i <= daysInMonth; i++) {
      days.push({ date: new Date(year, month, i), isCurrentMonth: true })
    }

    // Fill trailing empty days to complete the grid
    const remaining = 7 - (days.length % 7)
    if (remaining < 7) {
      for (let i = 1; i <= remaining; i++) {
        days.push({ date: new Date(year, month + 1, i), isCurrentMonth: false })
      }
    }

    return days
  }, [currentMonth])

  const monthLabel = useMemo(() => {
    const locale = toIntlLocale(i18n.language) ?? 'en'
    return new Intl.DateTimeFormat(locale, {
      year: 'numeric',
      month: 'long',
    }).format(currentMonth)
  }, [currentMonth, i18n.language])

  const weekDays = useMemo(() => {
    const locale = toIntlLocale(i18n.language) ?? 'en'
    const formatter = new Intl.DateTimeFormat(locale, {
      weekday: 'narrow',
    })

    return Array.from({ length: 7 }, (_, index) =>
      formatter.format(new Date(2023, 0, 1 + index))
    )
  }, [i18n.language])

  if (!checkinEnabled) {
    return null
  }

  if (isLoading) {
    return (
      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        <div className='p-6'>
          <div className='flex items-start justify-between gap-4'>
            <div className='flex items-center gap-3'>
              <Skeleton className='h-10 w-10 rounded-xl' />
              <div className='space-y-2'>
                <Skeleton className='h-5 w-32' />
                <Skeleton className='h-3 w-56' />
              </div>
            </div>
            <Skeleton className='h-9 w-28 rounded-md' />
          </div>
        </div>
      </Card>
    )
  }

  return (
    <TooltipProvider delay={100}>
      <ConfirmDialog
        open={makeupConfirmDate !== null}
        onOpenChange={(open) => {
          if (!open) setMakeupConfirmDate(null)
        }}
        title={t('Use makeup card')}
        desc={t('This will consume one makeup card for {{date}}.', {
          date: makeupConfirmDate ?? '',
        })}
        confirmText={t('Confirm')}
        isLoading={
          makeupConfirmDate !== null && makeupLoadingDate === makeupConfirmDate
        }
        handleConfirm={() => {
          if (makeupConfirmDate) {
            doMakeupCheckin(makeupConfirmDate)
            setMakeupConfirmDate(null)
          }
        }}
      />
      <Dialog
        open={turnstileModalVisible}
        onOpenChange={(open) => {
          setTurnstileModalVisible(open)
          if (!open) {
            setTurnstileWidgetKey((v) => v + 1)
          }
        }}
      >
        <DialogContent className='sm:max-w-md'>
          <DialogHeader>
            <DialogTitle>{t('Security Check')}</DialogTitle>
          </DialogHeader>
          <div className='text-muted-foreground text-sm'>
            {t('Please complete the security check to continue.')}
          </div>
          <div className='flex justify-center py-4'>
            <Turnstile
              key={turnstileWidgetKey}
              siteKey={turnstileSiteKey}
              onVerify={(token) => {
                doCheckin(token)
              }}
              onExpire={() => {
                setTurnstileWidgetKey((v) => v + 1)
              }}
            />
          </div>
        </DialogContent>
      </Dialog>

      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        {/* Header */}
        <div className='border-b p-4 sm:p-6'>
          <div className='flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between lg:gap-6'>
            <Button
              type='button'
              className='flex min-w-0 flex-1 items-start gap-3 rounded-lg text-left whitespace-normal outline-none'
              onClick={() => setCollapsed((v) => !v)}
            >
              <div className='bg-primary/10 text-primary flex h-10 w-10 shrink-0 items-center justify-center rounded-xl sm:h-11 sm:w-11'>
                <CalendarDays
                  className='h-4 w-4 sm:h-5 sm:w-5'
                  strokeWidth={2}
                />
              </div>
              <div className='min-w-0 flex-1'>
                <div className='flex flex-wrap items-center gap-1.5 sm:gap-2'>
                  <h3 className='text-base font-semibold tracking-tight sm:text-lg'>
                    {t('Daily Check-in')}
                  </h3>
                  {checkedToday && (
                    <div className='inline-flex items-center gap-1 rounded-md bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-600 sm:gap-1.5 sm:px-2.5 sm:text-xs dark:text-emerald-400'>
                      <Sparkles className='h-2.5 w-2.5 sm:h-3 sm:w-3' />
                      {t('Checked in')}
                    </div>
                  )}
                  <span className='text-muted-foreground inline-flex items-center'>
                    {collapsed ? (
                      <ChevronDown className='h-4 w-4' />
                    ) : (
                      <ChevronUp className='h-4 w-4' />
                    )}
                  </span>
                </div>
                <p className='text-muted-foreground mt-1 line-clamp-2 text-xs sm:text-sm'>
                  {checkedToday && todayAward !== undefined
                    ? `${t('Today')} +${formatQuotaWithCurrency(todayAward)}`
                    : t(
                        'Meet today consumption thresholds to trigger the rebate draw'
                      )}
                </p>
              </div>
            </Button>
            <div className='flex shrink-0 flex-col items-center gap-1.5 sm:flex-row sm:gap-3'>
              <Button
                onClick={() => doCheckin()}
                disabled={checkinLoading || checkedToday}
                size='sm'
                variant={checkedToday ? 'outline' : 'default'}
                className={cn(
                  'w-full sm:w-auto',
                  checkedToday &&
                    'border-emerald-300 text-emerald-600 dark:border-emerald-700 dark:text-emerald-400'
                )}
              >
                {checkinLoading ? (
                  t('Loading...')
                ) : checkedToday ? (
                  <>
                    <Check className='h-3.5 w-3.5' />
                    {t('Checked in')}
                  </>
                ) : (
                  t('Check in now')
                )}
              </Button>
              {!checkedToday && (
                <span className='text-muted-foreground text-[11px] sm:text-xs'>
                  {t('Once per day')}
                </span>
              )}
            </div>
          </div>
        </div>

        {!collapsed ? (
          <>
            <div className='grid gap-6 p-4 sm:p-6 xl:grid-cols-[minmax(0,1.45fr)_minmax(320px,0.92fr)]'>
              <div className='space-y-5'>
                <div className='grid gap-3 md:grid-cols-2 lg:grid-cols-4'>
                  <div className='bg-primary/5 rounded-2xl border px-4 py-4 md:col-span-2 lg:col-span-2'>
                    <div className='flex items-center gap-2'>
                      <Flame className='text-primary h-4 w-4' />
                      <div className='text-primary text-xs font-medium'>
                        {t('Current streak')}
                      </div>
                    </div>
                    <div className='mt-2 flex items-baseline gap-2'>
                      <div className='text-primary text-3xl font-bold tracking-tight tabular-nums'>
                        {currentStreakDays}
                      </div>
                      <div className='text-muted-foreground text-xs'>
                        {t('days')}
                      </div>
                    </div>
                    {nextMilestoneDays > 0 && (
                      <div className='mt-3 space-y-1.5'>
                        <div className='flex items-center justify-between text-xs'>
                          <span className='text-muted-foreground'>
                            {t('Next milestone')}: {nextMilestoneDays}{' '}
                            {t('days')}
                          </span>
                          <span className='text-primary font-medium tabular-nums'>
                            {Math.min(
                              Math.round(
                                (currentStreakDays / nextMilestoneDays) * 100
                              ),
                              100
                            )}
                            %
                          </span>
                        </div>
                        <div className='bg-primary/10 relative h-2 overflow-hidden rounded-full'>
                          <div
                            className='bg-primary h-full rounded-full transition-all duration-500'
                            style={{
                              width: `${Math.min((currentStreakDays / nextMilestoneDays) * 100, 100)}%`,
                            }}
                          />
                        </div>
                      </div>
                    )}
                  </div>

                  <div className='bg-muted/10 rounded-2xl border px-4 py-4'>
                    <div className='flex items-center gap-2'>
                      <CalendarDays className='text-muted-foreground h-3.5 w-3.5' />
                      <div className='text-muted-foreground text-xs font-medium'>
                        {t('Total check-ins')}
                      </div>
                    </div>
                    <div className='mt-2 text-2xl font-semibold tracking-tight tabular-nums'>
                      {checkinData?.stats?.total_checkins || 0}
                    </div>
                  </div>

                  <div className='bg-muted/10 rounded-2xl border px-4 py-4'>
                    <div className='flex items-center gap-2'>
                      <Wallet className='text-muted-foreground h-3.5 w-3.5' />
                      <div className='text-muted-foreground text-xs font-medium'>
                        {t('This month')}
                      </div>
                    </div>
                    <div className='mt-2 text-2xl font-semibold tracking-tight tabular-nums'>
                      {formatQuotaWithCurrency(monthlyQuota, {
                        digitsLarge: 0,
                      })}
                    </div>
                  </div>
                </div>

                <div className='grid gap-3 md:grid-cols-2'>
                  <div className='bg-muted/10 rounded-2xl border px-4 py-4'>
                    <div className='flex items-center gap-2'>
                      <Trophy className='text-muted-foreground h-3.5 w-3.5' />
                      <div className='text-muted-foreground text-xs font-medium'>
                        {t('Total earned')}
                      </div>
                    </div>
                    <div className='mt-2 text-2xl font-semibold tracking-tight tabular-nums'>
                      {formatQuotaWithCurrency(
                        checkinData?.stats?.total_quota || 0,
                        {
                          digitsLarge: 0,
                        }
                      )}
                    </div>
                  </div>

                  <div className='bg-muted/10 rounded-2xl border px-4 py-4'>
                    <div className='flex items-center gap-2'>
                      <RotateCcw className='text-muted-foreground h-3.5 w-3.5' />
                      <div className='text-muted-foreground text-xs font-medium'>
                        {t('Makeup cards')}
                      </div>
                    </div>
                    <div className='mt-2 text-2xl font-semibold tracking-tight tabular-nums'>
                      {makeupCards}
                    </div>
                    <div className='text-muted-foreground mt-1 text-xs leading-5'>
                      {makeupStatus?.enabled
                        ? t('Can recover missed days within {{days}} days', {
                            days: makeupStatus.max_backfill_days,
                          })
                        : t('Makeup disabled')}
                    </div>
                  </div>
                </div>

                <div className='rounded-2xl border bg-amber-50/50 p-4 text-sm dark:bg-amber-950/15'>
                  {nextMilestoneDays > 0 ? (
                    <div className='space-y-3'>
                      <div className='flex items-center justify-between'>
                        <div className='flex items-center gap-2 font-medium'>
                          <Trophy className='h-4 w-4 text-amber-600 dark:text-amber-400' />
                          {t('Next milestone')}: {nextMilestoneDays} {t('days')}
                        </div>
                        <div className='text-sm font-semibold text-amber-700 tabular-nums dark:text-amber-300'>
                          ≈{' '}
                          {formatQuotaWithCurrency(
                            progress?.next_milestone_estimated_reward ?? 0,
                            {
                              digitsLarge: 0,
                            }
                          )}
                        </div>
                      </div>

                      <div className='space-y-1.5'>
                        <div className='flex items-center justify-between text-xs'>
                          <span className='text-muted-foreground'>
                            {currentStreakDays} / {nextMilestoneDays}{' '}
                            {t('days')}
                          </span>
                          <span className='font-medium text-amber-600 tabular-nums dark:text-amber-400'>
                            {Math.min(
                              Math.round(
                                (currentStreakDays / nextMilestoneDays) * 100
                              ),
                              100
                            )}
                            %
                          </span>
                        </div>
                        <div className='relative h-2 overflow-hidden rounded-full bg-amber-200/50 dark:bg-amber-900/30'>
                          <div
                            className='h-full rounded-full bg-amber-500 transition-all duration-500 dark:bg-amber-400'
                            style={{
                              width: `${Math.min((currentStreakDays / nextMilestoneDays) * 100, 100)}%`,
                            }}
                          />
                        </div>
                      </div>

                      <div className='text-muted-foreground leading-6'>
                        {t(
                          'The higher your weekly spending, the greater the milestone reward. Current cycle net spend: {{amount}}, reward ratio: {{ratio}}%, tier cap: {{cap}}.',
                          {
                            amount: formatQuotaWithCurrency(
                              progress?.next_milestone_consumed_quota ?? 0,
                              { digitsLarge: 0 }
                            ),
                            ratio: (
                              (progress?.next_milestone_reward_ratio ?? 0) * 100
                            ).toFixed(2),
                            cap: formatQuotaWithCurrency(
                              progress?.next_milestone_reward_cap_quota ?? 0,
                              { digitsLarge: 0 }
                            ),
                          }
                        )}
                      </div>

                      {laterMilestoneRules.length > 0 ? (
                        <div className='bg-background/70 dark:bg-background/20 space-y-2 rounded-xl border border-amber-200/70 p-3 dark:border-amber-900/60'>
                          <div className='text-foreground text-sm font-medium'>
                            {t('Upcoming streak reward tiers')}
                          </div>
                          <div className='grid gap-2 md:grid-cols-3'>
                            {laterMilestoneRules.map((milestone) => {
                              const milestoneProgress = Math.min(
                                (currentStreakDays / milestone.days) * 100,
                                100
                              )
                              return (
                                <div
                                  key={milestone.days}
                                  className='bg-background/80 dark:bg-background/30 rounded-lg border px-3 py-2'
                                >
                                  <div className='flex items-center justify-between'>
                                    <span className='text-sm font-medium'>
                                      {milestone.days} {t('days')}
                                    </span>
                                    <span className='text-muted-foreground text-xs tabular-nums'>
                                      {(milestone.reward_ratio * 100).toFixed(
                                        1
                                      )}
                                      %
                                    </span>
                                  </div>
                                  <div className='bg-muted mt-1.5 h-1.5 overflow-hidden rounded-full'>
                                    <div
                                      className='h-full rounded-full bg-amber-500/60 transition-all duration-500 dark:bg-amber-400/60'
                                      style={{ width: `${milestoneProgress}%` }}
                                    />
                                  </div>
                                </div>
                              )
                            })}
                          </div>
                        </div>
                      ) : null}
                    </div>
                  ) : (
                    <div className='flex items-center gap-2 font-medium'>
                      <Trophy className='h-4 w-4 text-amber-600 dark:text-amber-400' />
                      {t('All configured streak milestones have been unlocked')}
                    </div>
                  )}
                </div>

                <div className='overflow-hidden rounded-2xl border'>
                  <div className='flex items-center justify-between border-b px-4 py-3 sm:px-5'>
                    <h4 className='text-sm font-semibold'>{monthLabel}</h4>
                    <div className='flex items-center gap-1'>
                      <Button
                        variant='ghost'
                        size='icon'
                        className='h-8 w-8'
                        onClick={handlePrevMonth}
                      >
                        <ChevronLeft className='h-4 w-4' />
                      </Button>
                      <Button
                        variant='ghost'
                        size='icon'
                        className='h-8 w-8'
                        onClick={handleNextMonth}
                      >
                        <ChevronRight className='h-4 w-4' />
                      </Button>
                    </div>
                  </div>

                  <div className='p-3 sm:p-4'>
                    <div className='grid grid-cols-7 gap-1'>
                      {weekDays.map((day) => (
                        <div
                          key={day}
                          className='text-muted-foreground flex h-8 items-center justify-center text-xs font-medium'
                        >
                          {day}
                        </div>
                      ))}

                      {calendarDays.map((dayObj, idx) => {
                        const dateStr = `${dayObj.date.getFullYear()}-${String(
                          dayObj.date.getMonth() + 1
                        ).padStart(2, '0')}-${String(
                          dayObj.date.getDate()
                        ).padStart(2, '0')}`
                        const isToday = dateStr === todayString
                        const dayRecord = checkinRecordsMap[dateStr]
                        const quotaAwarded = dayRecord?.quota_awarded
                        const isCheckedIn = quotaAwarded !== undefined
                        const isPastDay = dateStr < todayString
                        const canMakeup =
                          makeupStatus?.enabled === true &&
                          makeupCards > 0 &&
                          dayObj.isCurrentMonth &&
                          isPastDay &&
                          !isCheckedIn
                        const dayNum = dayObj.date.getDate()

                        const dayButton = (
                          <Button
                            key={idx}
                            variant={
                              isToday && !isCheckedIn ? 'default' : 'ghost'
                            }
                            disabled={!dayObj.isCurrentMonth}
                            className={cn(
                              'relative flex h-10 w-full flex-col items-center justify-center rounded-xl px-0 text-sm font-medium',
                              !dayObj.isCurrentMonth &&
                                'text-muted-foreground/35 cursor-default',
                              isToday &&
                                isCheckedIn &&
                                'bg-primary text-primary-foreground hover:bg-primary/90',
                              isToday && !isCheckedIn && 'hover:bg-primary/90',
                              !isToday &&
                                isCheckedIn &&
                                'bg-emerald-500/10 font-semibold text-emerald-700 hover:bg-emerald-500/15 dark:text-emerald-400',
                              !isToday &&
                                !isCheckedIn &&
                                canMakeup &&
                                'bg-amber-500/10 text-amber-700 hover:bg-amber-500/15 dark:text-amber-400'
                            )}
                          >
                            <span className='tabular-nums'>{dayNum}</span>
                            {isCheckedIn && isToday && (
                              <Check className='text-primary-foreground absolute bottom-0.5 h-3 w-3' />
                            )}
                            {isCheckedIn && !isToday && (
                              <Check className='absolute bottom-0.5 h-2.5 w-2.5 text-emerald-600 dark:text-emerald-400' />
                            )}
                            {canMakeup && (
                              <CircleDot className='absolute bottom-0.5 h-2.5 w-2.5 text-amber-600 dark:text-amber-400' />
                            )}
                          </Button>
                        )

                        if (isCheckedIn && dayObj.isCurrentMonth) {
                          return (
                            <Tooltip key={idx}>
                              <TooltipTrigger
                                render={dayButton}
                              ></TooltipTrigger>
                              <TooltipContent>
                                <div className='text-xs'>
                                  <div className='font-medium'>
                                    {dayRecord?.is_makeup
                                      ? t('Makeup check-in')
                                      : dayRecord?.soft_pity_hit
                                        ? t('Checked in · Top reward hit')
                                        : t('Checked in')}
                                  </div>
                                  <div className='text-muted-foreground mt-0.5'>
                                    +{formatQuotaWithCurrency(quotaAwarded)}
                                  </div>
                                </div>
                              </TooltipContent>
                            </Tooltip>
                          )
                        }

                        if (canMakeup) {
                          return (
                            <Tooltip key={idx}>
                              <TooltipTrigger
                                render={dayButton}
                              ></TooltipTrigger>
                              <TooltipContent>
                                <div className='space-y-2 text-xs'>
                                  <div className='font-medium'>
                                    {t('Missed check-in')}
                                  </div>
                                  <Button
                                    type='button'
                                    size='sm'
                                    variant='secondary'
                                    className='h-7 gap-1 px-2 text-xs'
                                    disabled={makeupLoadingDate === dateStr}
                                    onClick={() =>
                                      setMakeupConfirmDate(dateStr)
                                    }
                                  >
                                    <RotateCcw className='h-3 w-3' />
                                    {makeupLoadingDate === dateStr
                                      ? t('Loading...')
                                      : t('Use makeup card')}
                                  </Button>
                                </div>
                              </TooltipContent>
                            </Tooltip>
                          )
                        }

                        return dayButton
                      })}
                    </div>
                  </div>

                  <div className='text-muted-foreground border-t px-4 py-2.5 text-center text-xs'>
                    {t('Hover over dates for details')}
                  </div>
                </div>
              </div>

              <div className='space-y-3'>
                <div className='grid gap-3 sm:grid-cols-2 xl:grid-cols-1'>
                  <div className='bg-muted/10 rounded-2xl border px-4 py-4'>
                    <div className='flex items-center gap-2'>
                      <CircleDot className='text-muted-foreground h-3.5 w-3.5' />
                      <div className='text-muted-foreground text-xs font-medium'>
                        {t('Soft pity')}
                      </div>
                      <Tooltip>
                        <TooltipTrigger
                          render={
                            <button
                              type='button'
                              className='text-muted-foreground/60 hover:text-muted-foreground transition-colors'
                            >
                              <Info className='h-3 w-3' />
                            </button>
                          }
                        />
                        <TooltipContent side='top' className='max-w-[240px]'>
                          <p className='text-xs leading-5'>
                            {t(
                              'Each check-in has a chance to hit the top reward. The more consecutive misses, the higher the probability becomes.'
                            )}
                          </p>
                        </TooltipContent>
                      </Tooltip>
                    </div>
                    <div className='mt-2 text-2xl font-semibold tracking-tight tabular-nums'>
                      {nextSoftPityPercent.toFixed(2)}%
                    </div>
                    <div className='text-muted-foreground mt-1 text-xs leading-5'>
                      {t('Lucky value accumulating', {
                        count: progress?.soft_pity_miss_count ?? 0,
                      })}
                    </div>
                  </div>

                  <div className='bg-muted/10 rounded-2xl border px-4 py-4'>
                    <div className='flex items-center gap-2'>
                      <Sparkles className='text-muted-foreground h-3.5 w-3.5' />
                      <div className='text-muted-foreground text-xs font-medium'>
                        {t('Wheel status')}
                      </div>
                    </div>
                    <div className='mt-2 text-2xl font-semibold tracking-tight'>
                      {wheelUnlocked ? t('Unlocked') : t('Locked')}
                    </div>
                    <div className='text-muted-foreground mt-1 text-xs leading-5'>
                      {wheelUnlocked
                        ? t('Permanent unlock completed')
                        : t('Check in {{remaining}} more days to unlock', {
                            remaining: Math.max(
                              wheelUnlockTarget - currentStreakDays,
                              0
                            ),
                          })}
                    </div>
                    {!wheelUnlocked && (
                      <div className='mt-2'>
                        <div className='bg-muted relative h-1.5 overflow-hidden rounded-full'>
                          <div
                            className='bg-primary h-full rounded-full transition-all duration-500'
                            style={{
                              width: `${Math.min((currentStreakDays / wheelUnlockTarget) * 100, 100)}%`,
                            }}
                          />
                        </div>
                      </div>
                    )}
                  </div>
                </div>

                <div className='bg-muted/20 rounded-2xl border p-4 text-sm'>
                  <ul className='text-muted-foreground space-y-2 leading-6'>
                    <li>
                      {t('Check in daily to receive random quota rewards')}
                    </li>
                    <li>
                      {t('Rewards will be added directly to your balance')}
                    </li>
                    <li>
                      {t(
                        'Makeup check-ins only recover streak progress and do not grant daily rewards'
                      )}
                    </li>
                  </ul>
                </div>
              </div>
            </div>
          </>
        ) : null}
      </Card>
    </TooltipProvider>
  )
}
