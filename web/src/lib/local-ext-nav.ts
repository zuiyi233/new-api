import type { TFunction } from 'i18next'
import {
  ChartColumn,
  ClipboardCheck,
  Code2,
  FileClock,
  Gift,
  KeyRound,
  MessageSquareText,
  ReceiptText,
  ScrollText,
  Send,
  Sparkles,
  Ticket,
} from 'lucide-react'

import type { NavGroup } from '@/components/layout/types'
import { ROLE } from '@/lib/roles'

export function localExtNavGroups(t: TFunction): NavGroup[] {
  return [
    {
      id: 'local-ext',
      title: t('Extensions'),
      items: [
        {
          title: t('Welfare'),
          url: '/welfare',
          icon: Gift,
        },
        {
          title: t('Lottery'),
          url: '/lottery',
          icon: Sparkles,
        },
        {
          title: t('Token Usage'),
          url: '/token-usage',
          icon: ChartColumn,
        },
        {
          title: t('Order Claim'),
          url: '/order-claim',
          icon: ReceiptText,
        },
        {
          title: t('Chat Logs'),
          url: '/chat-logs',
          icon: MessageSquareText,
          requiredRole: ROLE.ADMIN,
        },
        {
          title: t('Code Center'),
          url: '/code-center',
          icon: Code2,
          requiredRole: ROLE.ADMIN,
        },
        {
          title: t('Extended Redemption Codes'),
          url: '/code-center/redemptions',
          icon: KeyRound,
          requiredRole: ROLE.ADMIN,
        },
        {
          title: t('Subscription Gift Quota'),
          url: '/code-center/subscription-plans',
          icon: Ticket,
          requiredRole: ROLE.ADMIN,
        },
        {
          title: t('Code Publication'),
          url: '/code-publication',
          icon: Send,
          requiredRole: ROLE.ADMIN,
        },
        {
          title: t('Registration Codes'),
          url: '/registration-codes',
          icon: ClipboardCheck,
          requiredRole: ROLE.ADMIN,
        },
        {
          title: t('Subscription Codes'),
          url: '/subscription-codes',
          icon: ScrollText,
          requiredRole: ROLE.ADMIN,
        },
        {
          title: t('Order Claim Admin'),
          url: '/order-claim-admin',
          icon: FileClock,
          requiredRole: ROLE.ADMIN,
        },
      ],
    },
  ]
}
