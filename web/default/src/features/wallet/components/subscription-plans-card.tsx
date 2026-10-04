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
import { useState, useEffect, useMemo, useCallback } from 'react'
import {
  Bot,
  CalendarClock,
  Check,
  Crown,
  Database,
  FolderKanban,
  Gift,
  History,
  Info,
  RefreshCw,
  Sparkles,
  Users,
  Zap,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatQuota } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useCurrentUnixTimestamp } from '@/hooks/use-current-unix-timestamp'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Progress } from '@/components/ui/progress'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { TitledCard } from '@/components/ui/titled-card'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  StatusBadge,
  dotColorMap,
  textColorMap,
} from '@/components/status-badge'
import {
  getPublicPlans,
  getSelfSubscriptionFull,
  updateBillingPreference,
} from '@/features/subscriptions/api'
import { SubscriptionPurchaseDialog } from '@/features/subscriptions/components/dialogs/subscription-purchase-dialog'
import {
  formatDuration,
  formatPlanTotalQuota,
  formatResetPeriod,
  getRemainingCalendarDays,
} from '@/features/subscriptions/lib'
import type {
  PlanRecord,
  ProductEntitlements,
  UserSubscriptionRecord,
} from '@/features/subscriptions/types'
import type { PaymentMethod, TopupInfo } from '../types'

interface SubscriptionPlansCardProps {
  topupInfo: TopupInfo | null
  onAvailabilityChange?: (available: boolean) => void
  userQuota?: number
  onPurchaseSuccess?: () => void | Promise<void>
}

function getEpayMethods(payMethods: PaymentMethod[] = []): PaymentMethod[] {
  return payMethods.filter(
    (m) => m?.type && m.type !== 'stripe' && m.type !== 'creem'
  )
}

function getBillingPreferenceLabel(
  preference: string,
  t: (key: string) => string
): string {
  switch (preference) {
    case 'subscription_first':
      return t('Subscription First')
    case 'wallet_first':
      return t('Wallet First')
    case 'subscription_only':
      return t('Subscription Only')
    case 'wallet_only':
      return t('Wallet Only')
    default:
      return preference
  }
}

function parseProductEntitlements(
  plan: PlanRecord['plan']
): ProductEntitlements {
  const raw = String(plan.product_entitlements_json || '').trim()
  if (!raw) return {}
  try {
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as ProductEntitlements)
      : {}
  } catch {
    return {}
  }
}

function formatBytes(value: unknown, t: (key: string) => string): string {
  const bytes = Number(value || 0)
  if (!Number.isFinite(bytes) || bytes <= 0) return t('Not configured')
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let size = bytes
  let unitIndex = 0
  while (size >= 1024 && unitIndex < units.length - 1) {
    size /= 1024
    unitIndex += 1
  }
  return `${Number(size.toFixed(size >= 10 ? 0 : 1))} ${units[unitIndex]}`
}

function formatEntitlementValue(
  value: unknown,
  t: (key: string, options?: Record<string, unknown>) => string,
  options?: { suffix?: string; booleanMode?: 'queue' }
): string {
  if (typeof value === 'boolean') {
    if (options?.booleanMode === 'queue') {
      return value ? t('Priority queue') : t('Standard queue')
    }
    return value ? t('Enabled') : t('Disabled')
  }
  if (value === undefined || value === null || value === '') {
    return t('Not configured')
  }
  if (typeof value === 'number') {
    return options?.suffix ? `${value} ${options.suffix}` : String(value)
  }
  return String(value)
}

export function SubscriptionPlansCard({
  topupInfo,
  onAvailabilityChange,
  userQuota,
  onPurchaseSuccess,
}: SubscriptionPlansCardProps) {
  const { t } = useTranslation()
  const nowTs = useCurrentUnixTimestamp()

  const [plans, setPlans] = useState<PlanRecord[]>([])
  const [activeSubscriptions, setActiveSubscriptions] = useState<
    UserSubscriptionRecord[]
  >([])
  const [allSubscriptions, setAllSubscriptions] = useState<
    UserSubscriptionRecord[]
  >([])
  const [billingPreference, setBillingPreference] =
    useState('subscription_first')
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)

  const [purchaseOpen, setPurchaseOpen] = useState(false)
  const [selectedPlan, setSelectedPlan] = useState<PlanRecord | null>(null)
  const [detailPlan, setDetailPlan] = useState<PlanRecord | null>(null)

  const enableStripe = !!topupInfo?.enable_stripe_topup
  const enableCreem = !!topupInfo?.enable_creem_topup
  const enableWaffoPancake = !!topupInfo?.enable_waffo_pancake_topup
  const enableOnlineTopUp = !!topupInfo?.enable_online_topup
  const epayMethods = useMemo(
    () => getEpayMethods(topupInfo?.pay_methods),
    [topupInfo?.pay_methods]
  )

  const fetchPlans = useCallback(async () => {
    try {
      const res = await getPublicPlans()
      if (res.success) {
        setPlans(res.data || [])
      }
    } catch {
      setPlans([])
    }
  }, [])

  const fetchSelfSubscription = useCallback(async () => {
    try {
      const res = await getSelfSubscriptionFull()
      if (res.success && res.data) {
        setBillingPreference(
          res.data.billing_preference || 'subscription_first'
        )
        setActiveSubscriptions(res.data.subscriptions || [])
        setAllSubscriptions(res.data.all_subscriptions || [])
      }
    } catch {
      // ignore
    }
  }, [])

  useEffect(() => {
    const init = async () => {
      setLoading(true)
      await Promise.all([fetchPlans(), fetchSelfSubscription()])
      setLoading(false)
    }
    init()
  }, [fetchPlans, fetchSelfSubscription])

  const handleRefresh = async () => {
    setRefreshing(true)
    try {
      await fetchSelfSubscription()
    } finally {
      setRefreshing(false)
    }
  }

  const handlePreferenceChange = async (pref: string) => {
    const previous = billingPreference
    setBillingPreference(pref)
    try {
      const res = await updateBillingPreference(pref)
      if (res.success) {
        toast.success(t('Updated successfully'))
        const normalized = res.data?.billing_preference || pref
        setBillingPreference(normalized)
      } else {
        toast.error(res.message || t('Update failed'))
        setBillingPreference(previous)
      }
    } catch {
      toast.error(t('Request failed'))
      setBillingPreference(previous)
    }
  }

  const hasActive = activeSubscriptions.length > 0
  const hasAny = allSubscriptions.length > 0
  const isAvailable = loading || plans.length > 0 || hasAny
  const disablePref = !hasActive
  const isSubPref =
    billingPreference === 'subscription_first' ||
    billingPreference === 'subscription_only'
  const displayPref =
    disablePref && isSubPref ? 'wallet_first' : billingPreference

  const planPurchaseCountMap = useMemo(() => {
    const map = new Map<number, number>()
    for (const sub of allSubscriptions) {
      const planId = sub?.subscription?.plan_id
      if (!planId) continue
      map.set(planId, (map.get(planId) || 0) + 1)
    }
    return map
  }, [allSubscriptions])

  useEffect(() => {
    onAvailabilityChange?.(isAvailable)
  }, [isAvailable, onAvailabilityChange])

  const planTitleMap = useMemo(() => {
    const map = new Map<number, string>()
    for (const p of plans) {
      if (p?.plan?.id) {
        map.set(p.plan.id, p.plan.title || '')
      }
    }
    return map
  }, [plans])

  const planMap = useMemo(() => {
    const map = new Map<number, PlanRecord['plan']>()
    for (const item of plans) {
      if (item?.plan?.id) {
        map.set(item.plan.id, item.plan)
      }
    }
    return map
  }, [plans])

  const getUsagePercent = (sub: UserSubscriptionRecord) => {
    const total = Number(sub?.subscription?.amount_total || 0)
    const used = Number(sub?.subscription?.amount_used || 0)
    if (total <= 0) return 0
    return Math.round((used / total) * 100)
  }

  if (loading) {
    return (
      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        <CardHeader className='border-b p-3 !pb-3 sm:p-5 sm:!pb-5'>
          <Skeleton className='h-6 w-32' />
        </CardHeader>
        <CardContent className='space-y-4 p-3 sm:p-5'>
          <Skeleton className='h-20 w-full' />
          <div className='grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3'>
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className='h-48 w-full' />
            ))}
          </div>
        </CardContent>
      </Card>
    )
  }

  if (plans.length === 0 && !hasAny) {
    return null
  }

  return (
    <>
      <TitledCard
        title={t('Subscription Plans')}
        description={t('Subscribe to a plan for model access')}
        icon={<Crown className='h-4 w-4' />}
        disableHoverEffect
        contentClassName='space-y-4 sm:space-y-5'
      >
        {/* My subscriptions & billing preference */}
        <div className='rounded-xl border p-3 sm:p-4'>
          <div className='flex flex-wrap items-center justify-between gap-2.5 sm:gap-3'>
            <div className='flex min-w-0 flex-wrap items-center gap-2'>
              <span className='text-sm font-medium'>
                {t('My Subscriptions')}
              </span>
              <span className='flex items-center gap-1.5 text-xs font-medium'>
                <span
                  className={cn(
                    'size-1.5 shrink-0 rounded-full',
                    hasActive ? dotColorMap.success : dotColorMap.neutral
                  )}
                  aria-hidden='true'
                />
                {hasActive ? (
                  <span className={cn(textColorMap.success)}>
                    {activeSubscriptions.length} {t('active')}
                  </span>
                ) : (
                  <span className='text-muted-foreground'>
                    {t('No Active')}
                  </span>
                )}
                {allSubscriptions.length > activeSubscriptions.length && (
                  <>
                    <span className='text-muted-foreground/30'>·</span>
                    <span className='text-muted-foreground'>
                      {allSubscriptions.length - activeSubscriptions.length}{' '}
                      {t('expired')}
                    </span>
                  </>
                )}
              </span>
            </div>
            <div className='flex w-full items-center gap-2 sm:w-auto'>
              <Select
                items={[
                  {
                    value: 'subscription_first',
                    label: (
                      <>
                        {getBillingPreferenceLabel('subscription_first', t)}
                        {disablePref ? ` (${t('No Active')})` : ''}
                      </>
                    ),
                  },
                  {
                    value: 'wallet_first',
                    label: getBillingPreferenceLabel('wallet_first', t),
                  },
                  {
                    value: 'subscription_only',
                    label: (
                      <>
                        {getBillingPreferenceLabel('subscription_only', t)}
                        {disablePref ? ` (${t('No Active')})` : ''}
                      </>
                    ),
                  },
                  {
                    value: 'wallet_only',
                    label: getBillingPreferenceLabel('wallet_only', t),
                  },
                ]}
                value={displayPref}
                onValueChange={(v) => v !== null && handlePreferenceChange(v)}
              >
                <SelectTrigger className='h-8 flex-1 text-xs sm:w-[140px] sm:flex-none'>
                  <SelectValue>
                    {getBillingPreferenceLabel(displayPref, t)}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    <SelectItem
                      value='subscription_first'
                      disabled={disablePref}
                    >
                      {getBillingPreferenceLabel('subscription_first', t)}
                      {disablePref ? ` (${t('No Active')})` : ''}
                    </SelectItem>
                    <SelectItem value='wallet_first'>
                      {getBillingPreferenceLabel('wallet_first', t)}
                    </SelectItem>
                    <SelectItem
                      value='subscription_only'
                      disabled={disablePref}
                    >
                      {getBillingPreferenceLabel('subscription_only', t)}
                      {disablePref ? ` (${t('No Active')})` : ''}
                    </SelectItem>
                    <SelectItem value='wallet_only'>
                      {getBillingPreferenceLabel('wallet_only', t)}
                    </SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              <Button
                variant='ghost'
                size='icon'
                className='h-8 w-8'
                onClick={handleRefresh}
                disabled={refreshing}
              >
                <RefreshCw
                  className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`}
                />
              </Button>
            </div>
          </div>

          {disablePref && isSubPref && (
            <p className='text-muted-foreground mt-2 text-xs'>
              {t(
                'Preference saved as {{pref}}, but no active subscription. Wallet will be used automatically.',
                {
                  pref:
                    billingPreference === 'subscription_only'
                      ? t('Subscription Only')
                      : t('Subscription First'),
                }
              )}
            </p>
          )}

          {hasAny && (
            <>
              <Separator className='my-3' />
              <div className='max-h-64 space-y-3 overflow-y-auto pr-1'>
                {allSubscriptions.map((sub) => {
                  const subscription = sub.subscription
                  const linkedPlan = subscription?.plan_id
                    ? planMap.get(subscription.plan_id)
                    : undefined
                  const totalAmount = Number(subscription?.amount_total || 0)
                  const usedAmount = Number(subscription?.amount_used || 0)
                  const remainAmount =
                    totalAmount > 0 ? Math.max(0, totalAmount - usedAmount) : 0
                  const planTitle =
                    planTitleMap.get(subscription?.plan_id) || ''
                  const remainDays = getRemainingCalendarDays(
                    subscription?.end_time || 0,
                    nowTs || 0
                  )
                  const usagePercent = getUsagePercent(sub)
                  const isExpired =
                    nowTs !== null && (subscription?.end_time || 0) < nowTs
                  const isCancelled = subscription?.status === 'cancelled'
                  const isActive =
                    subscription?.status === 'active' && !isExpired

                  return (
                    <div
                      key={subscription?.id}
                      className='bg-background rounded-md border p-3 text-xs'
                    >
                      <div className='flex items-center justify-between'>
                        <div className='flex items-center gap-2'>
                          <span className='font-medium'>
                            {planTitle
                              ? `${planTitle} · ${t('Subscription')} #${subscription?.id}`
                              : `${t('Subscription')} #${subscription?.id}`}
                          </span>
                          {isActive ? (
                            <StatusBadge
                              label={t('Active')}
                              variant='success'
                              copyable={false}
                            />
                          ) : isCancelled ? (
                            <StatusBadge
                              label={t('Cancelled')}
                              variant='neutral'
                              copyable={false}
                            />
                          ) : (
                            <StatusBadge
                              label={t('Expired')}
                              variant='neutral'
                              copyable={false}
                            />
                          )}
                        </div>
                        {isActive && (
                          <span className='text-muted-foreground'>
                            {t('{{count}} days remaining', {
                              count: remainDays,
                            })}
                          </span>
                        )}
                      </div>
                      <div className='text-muted-foreground mt-1.5'>
                        {isActive
                          ? t('Until')
                          : isCancelled
                            ? t('Cancelled at')
                            : t('Expired at')}{' '}
                        {new Date(
                          (subscription?.end_time || 0) * 1000
                        ).toLocaleString()}
                      </div>
                      {isActive && (subscription?.next_reset_time ?? 0) > 0 && (
                        <div className='text-muted-foreground mt-1'>
                          {t('Next reset')}:{' '}
                          {new Date(
                            subscription!.next_reset_time! * 1000
                          ).toLocaleString()}
                        </div>
                      )}
                      <div className='text-muted-foreground mt-1'>
                        {t('总额度')}:{' '}
                        {totalAmount > 0 ? (
                          <Tooltip>
                            <TooltipTrigger
                              render={<span className='cursor-help' />}
                            >
                              {formatQuota(usedAmount)}/
                              {formatQuota(totalAmount)} · {t('Remaining')}{' '}
                              {formatQuota(remainAmount)}
                            </TooltipTrigger>
                            <TooltipContent>
                              {t('Quota')}: {formatQuota(usedAmount)}/
                              {formatQuota(totalAmount)} · {t('Remaining')}{' '}
                              {formatQuota(remainAmount)}
                            </TooltipContent>
                          </Tooltip>
                        ) : (
                          formatPlanTotalQuota(linkedPlan, t)
                        )}
                        {totalAmount > 0 && (
                          <span className='ml-2'>
                            {t('Used')} {usagePercent}%
                          </span>
                        )}
                      </div>
                      {totalAmount > 0 && isActive && (
                        <Progress value={usagePercent} className='mt-2 h-1.5' />
                      )}
                    </div>
                  )
                })}
              </div>
            </>
          )}

          {!hasAny && (
            <p className='text-muted-foreground mt-2 text-xs'>
              {t('Subscribe to a plan for model access')}
            </p>
          )}
        </div>

        {/* Available plans */}
        {plans.length > 0 ? (
          <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
            {plans.map((p, index) => {
              const plan = p?.plan
              if (!plan) return null
              const price = formatBillingCurrencyFromUSD(
                Number(plan.price_amount || 0)
              )
              const isPopular = index === 0 && plans.length > 1
              const limit = Number(plan.max_purchase_per_user || 0)
              const count = planPurchaseCountMap.get(plan.id) || 0
              const reached = limit > 0 && count >= limit
              return (
                <Card
                  key={plan.id}
                  data-card-hover='false'
                  className={cn(
                    'min-h-[22rem]',
                    isPopular && 'border-primary/70 shadow-sm'
                  )}
                >
                  <CardContent className='flex h-full min-w-0 flex-col gap-4 p-4'>
                    <div className='flex min-w-0 items-start justify-between gap-3'>
                      <div className='min-w-0'>
                        <h4 className='line-clamp-2 text-base leading-6 font-semibold'>
                          {plan.title || t('Subscription Plans')}
                        </h4>
                        {plan.subtitle && (
                          <p className='text-muted-foreground mt-1 line-clamp-2 text-sm leading-5'>
                            {plan.subtitle}
                          </p>
                        )}
                      </div>
                      {isPopular && (
                        <StatusBadge
                          variant='info'
                          copyable={false}
                          className='shrink-0'
                        >
                          <Sparkles className='h-3 w-3' />
                          {t('Recommended')}
                        </StatusBadge>
                      )}
                    </div>

                    <div>
                      <span className='text-primary text-3xl font-bold'>
                        {price}
                      </span>
                    </div>

                    <div className='grid gap-2 text-xs'>
                      <CompactPlanFact
                        icon={CalendarClock}
                        label={t('Validity Period')}
                        value={formatDuration(plan, t)}
                      />
                      <CompactPlanFact
                        icon={Database}
                        label={t('Total quota')}
                        value={formatPlanTotalQuota(plan, t)}
                      />
                      <CompactPlanFact
                        icon={RefreshCw}
                        label={t('Quota Reset')}
                        value={formatResetPeriod(plan, t)}
                      />
                      {plan.upgrade_group && (
                        <CompactPlanFact
                          icon={Crown}
                          label={t('Upgrade group')}
                          value={plan.upgrade_group}
                        />
                      )}
                    </div>

                    <div className='mt-auto grid gap-2'>
                      <Button
                        variant='secondary'
                        className='w-full gap-2'
                        onClick={() => setDetailPlan(p)}
                      >
                        <Info className='h-4 w-4' />
                        {t('View Details')}
                      </Button>
                      {reached ? (
                        <Tooltip>
                          <TooltipTrigger render={<div />}>
                            <Button
                              variant='outline'
                              className='w-full'
                              disabled
                            >
                              {t('Limit Reached')}
                            </Button>
                          </TooltipTrigger>
                          <TooltipContent>
                            {t('Purchase limit reached')} ({count}/{limit})
                          </TooltipContent>
                        </Tooltip>
                      ) : (
                        <Button
                          variant='outline'
                          className='w-full'
                          onClick={() => {
                            setSelectedPlan(p)
                            setPurchaseOpen(true)
                          }}
                        >
                          {t('Subscribe Now')}
                        </Button>
                      )}
                    </div>
                  </CardContent>
                </Card>
              )
            })}
          </div>
        ) : (
          <p className='text-muted-foreground py-4 text-center text-sm'>
            {t('No plans available')}
          </p>
        )}
      </TitledCard>

      <SubscriptionPurchaseDialog
        open={purchaseOpen}
        onOpenChange={(open) => {
          setPurchaseOpen(open)
          if (!open) {
            fetchSelfSubscription()
          }
        }}
        plan={selectedPlan}
        enableStripe={enableStripe}
        enableCreem={enableCreem}
        enableWaffoPancake={enableWaffoPancake}
        enableOnlineTopUp={enableOnlineTopUp}
        epayMethods={epayMethods}
        userQuota={userQuota}
        onPurchaseSuccess={onPurchaseSuccess}
        purchaseLimit={
          selectedPlan?.plan?.max_purchase_per_user
            ? Number(selectedPlan.plan.max_purchase_per_user)
            : undefined
        }
        purchaseCount={
          selectedPlan?.plan?.id
            ? planPurchaseCountMap.get(selectedPlan.plan.id)
            : undefined
        }
      />

      <PlanDetailsDialog
        open={detailPlan !== null}
        onOpenChange={(open) => {
          if (!open) setDetailPlan(null)
        }}
        planRecord={detailPlan}
        purchaseCount={
          detailPlan?.plan?.id
            ? planPurchaseCountMap.get(detailPlan.plan.id) || 0
            : 0
        }
        onSubscribe={() => {
          if (!detailPlan) return
          setSelectedPlan(detailPlan)
          setDetailPlan(null)
          setPurchaseOpen(true)
        }}
      />
    </>
  )
}

function CompactPlanFact({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof CalendarClock
  label: string
  value: string
}) {
  return (
    <div className='bg-muted/30 min-w-0 rounded-md border px-3 py-2'>
      <div className='text-muted-foreground flex min-w-0 items-center gap-1.5 text-[11px]'>
        <Icon className='h-3.5 w-3.5 shrink-0' />
        <span className='min-w-0 truncate'>{label}</span>
      </div>
      <div className='mt-0.5 truncate text-sm font-medium'>{value}</div>
    </div>
  )
}

function PlanDetailsDialog({
  open,
  onOpenChange,
  planRecord,
  purchaseCount,
  onSubscribe,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  planRecord: PlanRecord | null
  purchaseCount: number
  onSubscribe: () => void
}) {
  const { t } = useTranslation()
  const plan = planRecord?.plan
  if (!plan) return null

  const giftQuotaAmount = Number(plan.gift_quota_amount || 0)
  const limit = Number(plan.max_purchase_per_user || 0)
  const reached = limit > 0 && purchaseCount >= limit
  const entitlements = parseProductEntitlements(plan)
  const features = Array.isArray(entitlements.features)
    ? entitlements.features.map((item) => String(item))
    : []

  const planFacts = [
    {
      icon: CalendarClock,
      label: t('Validity Period'),
      value: formatDuration(plan, t),
    },
    {
      icon: RefreshCw,
      label: t('Quota Reset'),
      value: formatResetPeriod(plan, t),
    },
    {
      icon: Database,
      label: t('Total quota'),
      value: formatPlanTotalQuota(plan, t),
    },
    {
      icon: Gift,
      label: t('Gift quota'),
      value:
        giftQuotaAmount > 0
          ? formatBillingCurrencyFromUSD(giftQuotaAmount)
          : t('None'),
    },
    {
      icon: Users,
      label: t('Purchase limit'),
      value: limit > 0 ? `${purchaseCount}/${limit}` : t('Unlimited'),
    },
  ]

  const entitlementFacts = [
    {
      icon: Database,
      label: t('Backend storage'),
      value: formatBytes(entitlements.backend_storage_quota_bytes, t),
    },
    {
      icon: Database,
      label: t('Vector memory'),
      value: formatBytes(entitlements.vector_memory_quota_bytes, t),
    },
    {
      icon: FolderKanban,
      label: t('Max projects'),
      value: formatEntitlementValue(entitlements.max_projects, t),
    },
    {
      icon: Bot,
      label: t('Monthly agent runs'),
      value: formatEntitlementValue(entitlements.monthly_agent_runs, t, {
        suffix: t('runs'),
      }),
    },
    {
      icon: Zap,
      label: t('Concurrent runs'),
      value: formatEntitlementValue(entitlements.max_concurrent_runs, t),
    },
    {
      icon: History,
      label: t('Chapter history'),
      value: formatEntitlementValue(entitlements.chapter_history_limit, t),
    },
    {
      icon: Crown,
      label: t('Queue'),
      value: formatEntitlementValue(entitlements.priority_queue, t, {
        booleanMode: 'queue',
      }),
    },
  ]

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='max-h-[90vh] overflow-y-auto max-sm:w-[calc(100vw-1.5rem)] sm:max-w-4xl'>
        <DialogHeader>
          <DialogTitle className='flex items-center gap-2'>
            <Crown className='h-5 w-5' />
            {plan.title || t('Subscription Plans')}
          </DialogTitle>
          {plan.subtitle && (
            <DialogDescription>{plan.subtitle}</DialogDescription>
          )}
        </DialogHeader>

        <div className='space-y-5'>
          <div className='flex flex-col gap-3 rounded-lg border p-4 sm:flex-row sm:items-end sm:justify-between'>
            <div>
              <div className='text-primary text-3xl font-bold'>
                {formatBillingCurrencyFromUSD(Number(plan.price_amount || 0))}
              </div>
              {plan.upgrade_group && (
                <div className='text-muted-foreground mt-1 text-sm'>
                  {t('Upgrade group')}: {plan.upgrade_group}
                </div>
              )}
            </div>
            <Button onClick={onSubscribe} disabled={reached}>
              {reached ? t('Limit Reached') : t('Subscribe Now')}
            </Button>
          </div>

          <div className='space-y-2'>
            <div className='text-sm font-medium'>{t('Plan Summary')}</div>
            <div className='grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3'>
              {planFacts.map((item) => {
                const Icon = item.icon
                return (
                  <div
                    key={item.label}
                    className='bg-muted/30 min-w-0 rounded-md border p-3'
                  >
                    <div className='text-muted-foreground flex min-w-0 items-center gap-1.5 text-xs'>
                      <Icon className='h-3.5 w-3.5 shrink-0' />
                      <span className='min-w-0 truncate'>{item.label}</span>
                    </div>
                    <div className='mt-1 text-sm font-medium break-words'>
                      {item.value}
                    </div>
                  </div>
                )
              })}
            </div>
          </div>

          {plan.product_key && (
            <div className='space-y-2'>
              <div className='text-sm font-medium'>
                {t('Product entitlements')}
              </div>
              <div className='grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3'>
                {entitlementFacts.map((item) => {
                  const Icon = item.icon
                  return (
                    <div
                      key={item.label}
                      className='text-muted-foreground flex min-w-0 items-start gap-2 rounded-md border p-3 text-xs'
                    >
                      <Icon className='mt-0.5 h-3.5 w-3.5 shrink-0' />
                      <span className='min-w-0'>
                        <span className='block truncate'>{item.label}</span>
                        <span className='text-foreground mt-0.5 block font-medium break-words'>
                          {item.value}
                        </span>
                      </span>
                    </div>
                  )
                })}
              </div>
            </div>
          )}

          {features.length > 0 && (
            <div className='space-y-2'>
              <div className='text-sm font-medium'>{t('Features')}</div>
              <div className='flex flex-wrap gap-1.5'>
                {features.map((feature) => (
                  <span
                    key={feature}
                    className='bg-muted text-muted-foreground inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs'
                  >
                    <Check className='h-3 w-3' />
                    {feature}
                  </span>
                ))}
              </div>
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}
