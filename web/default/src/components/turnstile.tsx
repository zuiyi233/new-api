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
import { useEffect, useRef } from 'react'

declare global {
  interface Window {
    turnstile?: {
      render: (
        element: HTMLElement,
        options: Record<string, unknown>
      ) => string
      remove: (widgetId: string) => void
      reset: (widgetId: string) => void
    }
  }
}

interface TurnstileProps {
  siteKey: string
  onVerify: (token: string) => void
  onExpire?: () => void
  className?: string
}

const TURNSTILE_SCRIPT_ID = 'cf-turnstile'
const TURNSTILE_SCRIPT_URL =
  'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'

/**
 * Callbacks registered while the Turnstile script is still loading. The
 * module-level list (not a single slot) keeps every mounted instance's render
 * from being dropped when the script finishes loading, while the single
 * shared script tag means the onload handler is only attached once, so no
 * instance ends up double-rendered.
 */
let pendingReadyCallbacks: Array<() => void> = []

function ensureTurnstileReady(onReady: () => void): void {
  if (window.turnstile) {
    onReady()
    return
  }
  let script = document.getElementById(
    TURNSTILE_SCRIPT_ID
  ) as HTMLScriptElement | null
  if (!script) {
    script = document.createElement('script')
    script.id = TURNSTILE_SCRIPT_ID
    script.src = TURNSTILE_SCRIPT_URL
    script.async = true
    script.defer = true
    document.head.appendChild(script)
  }
  pendingReadyCallbacks.push(onReady)
  script.onload = () => {
    const callbacks = pendingReadyCallbacks
    pendingReadyCallbacks = []
    for (const callback of callbacks) callback()
  }
}

export function Turnstile({
  siteKey,
  onVerify,
  onExpire,
  className,
}: TurnstileProps) {
  const ref = useRef<HTMLDivElement | null>(null)
  const widgetIdRef = useRef<string | null>(null)
  const callbacksRef = useRef({ onVerify, onExpire })
  useEffect(() => {
    callbacksRef.current = { onVerify, onExpire }
  })

  useEffect(() => {
    const buildOptions = (): Record<string, unknown> => ({
      sitekey: siteKey,
      callback: (token: string) => callbacksRef.current.onVerify(token),
      'error-callback': () => {
        callbacksRef.current.onExpire?.()
        restoreWidget()
      },
      'expired-callback': () => {
        callbacksRef.current.onExpire?.()
        restoreWidget()
      },
    })

    const mountWidget = () => {
      if (!window.turnstile || !ref.current || widgetIdRef.current) return
      try {
        widgetIdRef.current =
          window.turnstile.render(ref.current, buildOptions()) || null
      } catch {
        /* element already rendered; keep the existing widget */
      }
    }

    const restoreWidget = () => {
      if (!window.turnstile) return
      const widgetId = widgetIdRef.current
      if (widgetId) {
        try {
          window.turnstile.reset(widgetId)
          return
        } catch {
          try {
            window.turnstile.remove(widgetId)
          } catch {
            /* ignore */
          }
          widgetIdRef.current = null
        }
      }
      mountWidget()
    }

    const removePendingCallback = () => {
      const index = pendingReadyCallbacks.indexOf(mountWidget)
      if (index >= 0) pendingReadyCallbacks.splice(index, 1)
    }

    const removeWidget = () => {
      if (widgetIdRef.current) {
        try {
          window.turnstile?.remove(widgetIdRef.current)
        } catch {
          /* ignore */
        }
        widgetIdRef.current = null
      }
    }

    ensureTurnstileReady(mountWidget)

    return () => {
      removePendingCallback()
      removeWidget()
    }
  }, [siteKey])

  return <div ref={ref} className={className} />
}
