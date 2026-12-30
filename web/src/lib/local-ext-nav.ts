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
import type { TFunction } from 'i18next'
import {
  ChartColumn,
  ClipboardCheck,
  Code2,
  FileClock,
  Gift,
  MessageSquareText,
  ReceiptText,
  ScrollText,
  Send,
  ShieldAlert,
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
        {
          title: t('Billing Guard'),
          url: '/billing-guard',
          icon: ShieldAlert,
          requiredRole: ROLE.ADMIN,
        },
      ],
    },
  ]
}
