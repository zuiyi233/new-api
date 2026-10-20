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
// LOCAL-ADAPT: upstream 5e9595190 — 跟随指针的落点提示。上游按卡片视图另给了
// 浮层外观分支，本地只有表格视图，故固定用表内样式（无边框/阴影浮层）。
import { useSyncExternalStore } from 'react'
import { toIntlLocale } from '@/i18n/languages'
import { ArrowDownToLine, Layers } from 'lucide-react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { formatNumber } from '@/lib/format'
import { Badge } from '@/components/ui/badge'
import type { useChannelPriorityOrder } from '../hooks/use-channel-priority-order'
import type { Channel } from '../types'

export function ChannelPriorityDropHint(props: {
  container: HTMLElement | null
  order: ReturnType<typeof useChannelPriorityOrder>
  channels: Channel[]
}) {
  const { t, i18n } = useTranslation()
  const hover = useSyncExternalStore(
    props.order.previewStore.subscribe,
    props.order.previewStore.getSnapshot
  )
  if (!props.container || !hover.drop) return null
  const joining = hover.drop.position === 'same'
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const targetPriority =
    props.channels.find((item) => item.id === hover.drop?.target_id)
      ?.priority ?? 0
  const priority =
    hover.preview?.items.find((item) => item.id === hover.drop?.id)?.priority ??
    targetPriority
  let detail = t('Use the same priority as the highlighted channels')
  if (!joining) {
    detail = hover.preview
      ? t('New priority: {{priority}}', {
          priority: formatNumber(priority, locale),
        })
      : t('Calculating priority...')
  }
  return createPortal(
    <div data-priority-hint className='text-popover-foreground p-3'>
      <Badge
        variant={joining ? 'default' : 'secondary'}
        className='h-auto min-h-7 w-full justify-start gap-2 rounded-lg px-2.5 py-1.5 text-sm leading-snug whitespace-normal'
      >
        {joining ? (
          <Layers aria-hidden className='shrink-0' />
        ) : (
          <ArrowDownToLine aria-hidden className='shrink-0' />
        )}
        <span>
          {joining
            ? t('Release to join priority {{priority}}', {
                priority: formatNumber(priority, locale),
              })
            : t('Release to insert a new priority tier')}
        </span>
      </Badge>
      <p className='text-muted-foreground mt-2 text-xs leading-relaxed'>
        {detail}
      </p>
    </div>,
    props.container
  )
}
