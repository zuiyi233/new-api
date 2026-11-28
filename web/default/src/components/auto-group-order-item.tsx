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
import type { ReactNode } from 'react'
import { ArrowDown, ArrowUp, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'

// LOCAL-ADAPT: upstream c27abf362 — 从 keys 的自动分组排序项抽成共享组件，
// 供「模型广场排序」等有序列表复用。本地保持 up/down 按钮交互（无拖拽），
// 与 keys 编辑器一致。
type AutoGroupOrderItemProps = {
  group: string
  /** 排序值，与展示名不同时填写；默认使用 `group`。 */
  value?: string
  index: number
  count: number
  leading?: ReactNode
  children?: ReactNode
  onMove: (index: number, direction: 'up' | 'down') => void
  onRemove: (group: string) => void
}

export function AutoGroupOrderItem(props: AutoGroupOrderItemProps) {
  const { t } = useTranslation()

  return (
    <li className='bg-background flex min-w-0 items-center gap-2 rounded-lg border px-3 py-2'>
      {props.leading}
      <div className='flex min-w-0 flex-1 flex-wrap items-center gap-2'>
        <span
          className='min-w-0 truncate text-sm font-medium'
          title={props.group}
        >
          {props.group}
        </span>
        {props.children}
      </div>
      <div className='flex shrink-0 gap-1'>
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          disabled={props.index === 0}
          aria-label={t('Move {{group}} up', { group: props.group })}
          onClick={() => props.onMove(props.index, 'up')}
        >
          <ArrowUp aria-hidden='true' className='size-4' />
        </Button>
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          disabled={props.index === props.count - 1}
          aria-label={t('Move {{group}} down', { group: props.group })}
          onClick={() => props.onMove(props.index, 'down')}
        >
          <ArrowDown aria-hidden='true' className='size-4' />
        </Button>
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          aria-label={t('Remove {{group}}', { group: props.group })}
          onClick={() => props.onRemove(props.value ?? props.group)}
        >
          <X aria-hidden='true' className='size-4' />
        </Button>
      </div>
    </li>
  )
}
