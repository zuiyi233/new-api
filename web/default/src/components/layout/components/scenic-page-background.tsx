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
import type { CSSProperties, ReactNode } from 'react'
import { useSystemConfigStore } from '@/stores/system-config-store'
import { cn } from '@/lib/utils'

type ScenicPageBackgroundProps = {
  children?: ReactNode
  className?: string
}

function isSupportedBackgroundUrl(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) return false
  const lower = trimmed.toLowerCase()
  return (
    lower.startsWith('http://') ||
    lower.startsWith('https://') ||
    (trimmed.startsWith('/') && !trimmed.startsWith('//'))
  )
}

function sanitizeUrlForCss(url: string): string {
  const sanitized = url
    .replace(/\\/g, '\\\\')
    .replace(/'/g, "\\'")
    .replace(/"/g, '\\"')
    .replace(/\)/g, '\\)')
    .replace(/;/g, '\\;')
  return `'${sanitized}'`
}

export function ScenicPageBackground(props: ScenicPageBackgroundProps) {
  const pageBackgroundUrl = useSystemConfigStore(
    (state) => state.config.pageBackgroundUrl
  )
  const resolvedBackgroundUrl = pageBackgroundUrl?.trim() ?? ''
  const hasBackground = isSupportedBackgroundUrl(resolvedBackgroundUrl)
  const backgroundStyle = hasBackground
    ? ({
        '--scenic-page-background-image': `url(${sanitizeUrlForCss(resolvedBackgroundUrl)})`,
      } as CSSProperties)
    : undefined

  return (
    <div
      className={cn(
        'bg-background relative flex min-h-0 flex-1 flex-col overflow-hidden',
        hasBackground &&
          'before:pointer-events-none before:absolute before:inset-0 before:bg-[image:var(--scenic-page-background-image)] before:bg-cover before:bg-center before:bg-no-repeat',
        hasBackground &&
          'after:pointer-events-none after:absolute after:inset-0 after:bg-[linear-gradient(90deg,color-mix(in_oklch,var(--background)_84%,transparent)_0%,color-mix(in_oklch,var(--background)_50%,transparent)_44%,color-mix(in_oklch,var(--background)_72%,transparent)_100%),linear-gradient(180deg,color-mix(in_oklch,var(--background)_52%,transparent)_0%,color-mix(in_oklch,var(--background)_74%,transparent)_100%)]',
        props.className
      )}
      style={backgroundStyle}
    >
      <div className='relative z-10 flex min-h-0 flex-1 flex-col'>
        {props.children}
      </div>
    </div>
  )
}
