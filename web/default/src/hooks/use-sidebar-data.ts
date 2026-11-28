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
import {
  Activity,
  AlertTriangle,
  BarChart3,
  Bookmark,
  Box,
  Bot,
  CreditCard,
  FileText,
  FlaskConical,
  Gift,
  Image,
  Key,
  LayoutDashboard,
  ListTodo,
  MessageSquare,
  PackageOpen,
  PlugZap,
  QrCode,
  Radio,
  Send,
  Settings,
  ShoppingCart,
  Workflow,
  Ticket,
  User,
  Users,
  Wallet,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useAuthStore } from '@/stores/auth-store'
import { ROLE } from '@/lib/roles'
import { useStatus } from '@/hooks/use-status'
import { type SidebarBadges, type SidebarData } from '@/components/layout/types'

/**
 * Root navigation groups for the application sidebar.
 *
 * These are shown when the URL does not match any nested sidebar view
 * registered in `layout/lib/sidebar-view-registry.ts`.
 */
export function useSidebarData(badges: SidebarBadges = {}): SidebarData {
  const { t } = useTranslation()
  const { status } = useStatus()
  const userRole = useAuthStore((s) => s.auth.user?.role)
  const checkinEnabled = status?.checkin_enabled === true
  const lotteryEnabled = status?.lottery_enabled === true
  const welfareEnabled = checkinEnabled || lotteryEnabled
  // LOCAL-ADAPT: upstream dfd3cd893 — 系统设置仅对 root(SUPER_ADMIN) 可见，
  // 非 root 管理员不再在侧边栏看到该入口(路由层仍有 beforeLoad 兜底)。
  const isRoot = userRole === ROLE.SUPER_ADMIN

  return {
    navGroups: [
      {
        id: 'chat',
        title: t('Chat'),
        items: [
          {
            title: t('Playground'),
            url: '/playground',
            icon: FlaskConical,
          },
          {
            title: t('Chat'),
            icon: MessageSquare,
            type: 'chat-presets',
          },
          {
            title: t('Chat2Link'),
            url: '/chat2link',
            icon: Bot,
          },
        ],
      },
      {
        id: 'general',
        title: t('General'),
        items: [
          {
            title: t('Overview'),
            url: '/dashboard/overview',
            icon: Activity,
          },
          {
            title: t('Dashboard'),
            url: '/dashboard/models',
            icon: LayoutDashboard,
          },
          {
            title: t('Token Usage'),
            url: '/token-usage',
            icon: BarChart3,
          },
          {
            title: t('API Keys'),
            url: '/keys',
            icon: Key,
          },
          {
            title: t('Usage Logs'),
            url: '/usage-logs/common',
            icon: FileText,
          },
          {
            title: t('Task Logs'),
            url: '/usage-logs/task',
            activeUrls: ['/usage-logs/drawing'],
            configUrls: ['/usage-logs/drawing', '/usage-logs/task'],
            icon: ListTodo,
          },
          {
            title: t('Billing settle alerts'),
            url: '/usage-logs/billing-alerts',
            configUrls: ['/usage-logs/billing-alerts'],
            icon: AlertTriangle,
          },
          {
            title: t('Midjourney Logs'),
            url: '/midjourney',
            icon: Image,
          },
        ],
      },
      {
        id: 'personal',
        title: t('Personal'),
        items: [
          {
            title: t('Wallet'),
            url: '/wallet',
            icon: Wallet,
          },
          ...(welfareEnabled
            ? [
                {
                  title: t('Welfare Activities'),
                  url: '/welfare',
                  icon: Gift,
                },
              ]
            : []),
          {
            title: t('Profile'),
            url: '/profile',
            icon: User,
          },
          {
            title: t('Order Claim'),
            url: '/order-claim',
            icon: ShoppingCart,
          },
        ],
      },
      {
        id: 'admin',
        title: t('Admin'),
        items: [
          {
            title: t('Channels'),
            url: '/channels',
            icon: Radio,
          },
          {
            title: t('Models'),
            url: '/models/metadata',
            icon: Box,
          },
          {
            title: t('Users'),
            url: '/users',
            icon: Users,
          },
          {
            title: t('Redemption Codes'),
            url: '/redemption-codes',
            icon: Ticket,
          },
          {
            title: t('Registration Codes'),
            url: '/registration-codes',
            icon: QrCode,
          },
          {
            title: t('Subscription Codes'),
            url: '/subscription-codes',
            icon: Bookmark,
          },
          {
            title: t('Code Center'),
            url: '/code-center',
            icon: BarChart3,
          },
          {
            title: t('Code Publication'),
            url: '/code-publication',
            icon: Send,
          },
          {
            title: t('Order Claims Management'),
            url: '/order-claim-admin',
            icon: PackageOpen,
          },
          {
            title: t('Subscription Management'),
            url: '/subscriptions',
            icon: CreditCard,
          },
          ...(isRoot
            ? [
                {
                  title: t('Task Plugins'),
                  url: '/task-plugins',
                  icon: PlugZap,
                },
                {
                  title: t('Request processing'),
                  url: '/request-processing',
                  icon: Workflow,
                },
                {
                  title: t('System Settings'),
                  url: '/system-settings/site',
                  activeUrls: ['/system-settings'],
                  icon: Settings,
                  // Model pricing lives in System Settings.
                  badge: badges.modelPricing,
                },
              ]
            : []),
        ],
      },
    ],
  }
}
