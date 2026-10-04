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
import { useEffect, useId, useRef } from 'react'
import { cn } from '@/lib/utils'

export type TelegramAuthUser = {
  id: number
  first_name?: string
  last_name?: string
  username?: string
  photo_url?: string
  auth_date: number
  hash: string
}

type TelegramLoginWidgetProps = {
  botName: string
  onAuth: (user: TelegramAuthUser) => void
  disabled?: boolean
  className?: string
  buttonSize?: 'large' | 'medium' | 'small'
  requestWriteAccess?: boolean
}

declare global {
  interface Window {
    __telegramAuthHandlers?: Record<string, (user: TelegramAuthUser) => void>
  }
}

/**
 * Official Telegram Login Widget (script injection).
 * Requires bot domain allow-list configuration on BotFather.
 */
export function TelegramLoginWidget({
  botName,
  onAuth,
  disabled = false,
  className,
  buttonSize = 'large',
  requestWriteAccess = true,
}: TelegramLoginWidgetProps) {
  const containerRef = useRef<HTMLDivElement>(null)
  const onAuthRef = useRef(onAuth)
  const reactId = useId()
  const handlerKey = `tg_${reactId.replace(/:/g, '')}`

  useEffect(() => {
    onAuthRef.current = onAuth
  }, [onAuth])

  useEffect(() => {
    if (!botName) return

    const container = containerRef.current
    if (!container) return

    window.__telegramAuthHandlers = window.__telegramAuthHandlers || {}
    window.__telegramAuthHandlers[handlerKey] = (user) => {
      onAuthRef.current(user)
    }

    // Named global trampoline required by Telegram's data-onauth attribute
    const globalName = `__onTelegramAuth_${handlerKey}`
    ;(window as unknown as Record<string, unknown>)[globalName] = (
      user: TelegramAuthUser
    ) => {
      window.__telegramAuthHandlers?.[handlerKey]?.(user)
    }

    container.innerHTML = ''
    const script = document.createElement('script')
    script.src = 'https://telegram.org/js/telegram-widget.js?22'
    script.async = true
    script.setAttribute('data-telegram-login', botName)
    script.setAttribute('data-size', buttonSize)
    script.setAttribute('data-onauth', `${globalName}(user)`)
    script.setAttribute('data-userpic', 'false')
    if (requestWriteAccess) {
      script.setAttribute('data-request-access', 'write')
    }
    container.appendChild(script)

    return () => {
      if (window.__telegramAuthHandlers) {
        delete window.__telegramAuthHandlers[handlerKey]
      }
      delete (window as unknown as Record<string, unknown>)[globalName]
      container.innerHTML = ''
    }
  }, [botName, buttonSize, handlerKey, requestWriteAccess])

  if (!botName) return null

  return (
    <div
      className={cn(
        'flex w-full justify-center',
        disabled && 'pointer-events-none opacity-50',
        className
      )}
      aria-disabled={disabled}
    >
      <div ref={containerRef} className='min-h-10' />
    </div>
  )
}
