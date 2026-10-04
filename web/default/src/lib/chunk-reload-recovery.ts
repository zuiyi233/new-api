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

const CHUNK_RELOAD_STORAGE_KEY = 'newapi:default:chunk-reload'
const CHUNK_RELOAD_COOLDOWN_MS = 60 * 1000
const CLICK_TARGET_MAX_AGE_MS = 10 * 1000
const RECOVERY_RELOAD_DELAY_MS = 80
const REASON_MAX_LENGTH = 240

let installed = false
let reloadScheduled = false
let lastClickedNavigation:
  | {
      readonly at: number
      readonly href: string
    }
  | undefined

interface ReloadMarker {
  readonly at: number
  readonly href: string
  readonly reason: string
}

export function installChunkReloadRecovery(): void {
  if (installed || !canUseBrowserGlobals()) return
  installed = true

  window.addEventListener('error', handleWindowError, true)
  window.addEventListener('unhandledrejection', handleUnhandledRejection)
  document.addEventListener('click', handleDocumentClick, true)
}

export function requestChunkReloadRecovery(error: unknown): boolean {
  if (!canUseBrowserGlobals() || !isChunkLoadFailure(error)) return false
  if (reloadScheduled) return true

  const now = Date.now()
  if (wasRecentlyReloaded(now)) return false

  reloadScheduled = true
  const targetHref = getRecoveryTargetHref(now)
  writeReloadMarker({
    at: now,
    href: targetHref,
    reason: getFailureReason(error),
  })

  window.setTimeout(() => {
    if (targetHref === window.location.href) {
      window.location.reload()
    } else {
      window.location.assign(targetHref)
    }
  }, RECOVERY_RELOAD_DELAY_MS)

  return true
}

export function canShowChunkReloadRecovery(error: unknown): boolean {
  if (!canUseBrowserGlobals() || !isChunkLoadFailure(error)) return false
  return reloadScheduled || !wasRecentlyReloaded(Date.now())
}

export function isChunkLoadFailure(error: unknown): boolean {
  if (error === null || error === undefined) return false

  if (typeof error === 'string') {
    return textContainsChunkFailure(error)
  }

  if (isPromiseRejectionEvent(error)) {
    return isChunkLoadFailure(error.reason)
  }

  if (isErrorEvent(error)) {
    const filename = error.filename || getStaticAssetUrl(error.error)
    if (isHtmlReturnedAsScriptError(error.message, filename)) return true
    if (textContainsChunkFailure(error.message)) return true
    return isChunkLoadFailure(error.error)
  }

  if (isResourceLoadEvent(error)) {
    return getEventTargetStaticAssetUrl(error) !== undefined
  }

  if (typeof error === 'object') {
    const url = getStaticAssetUrl(error)
    const text = getObjectDiagnosticText(error)
    if (url && isHtmlReturnedAsScriptError(text, url)) return true
    if (url && textContainsChunkFailure(text)) return true
    return textContainsChunkFailure(text)
  }

  return false
}

function handleWindowError(event: ErrorEvent | Event): void {
  if (!requestChunkReloadRecovery(event)) return
  event.preventDefault()
}

function handleUnhandledRejection(event: PromiseRejectionEvent): void {
  if (!requestChunkReloadRecovery(event)) return
  event.preventDefault()
}

function handleDocumentClick(event: MouseEvent): void {
  if (!isPlainPrimaryClick(event)) return
  const anchor = findAnchor(event.target)
  if (!anchor || !isSameOriginDocumentNavigation(anchor)) return

  lastClickedNavigation = {
    at: Date.now(),
    href: anchor.href,
  }
}

function canUseBrowserGlobals(): boolean {
  return typeof window !== 'undefined' && typeof document !== 'undefined'
}

function wasRecentlyReloaded(now: number): boolean {
  const marker = readReloadMarker()
  if (!marker) return false
  return now - marker.at < CHUNK_RELOAD_COOLDOWN_MS
}

function readReloadMarker(): ReloadMarker | undefined {
  try {
    const raw = window.sessionStorage.getItem(CHUNK_RELOAD_STORAGE_KEY)
    if (!raw) return undefined
    const parsed = JSON.parse(raw) as Partial<ReloadMarker>
    if (typeof parsed.at !== 'number') return undefined
    if (typeof parsed.href !== 'string') return undefined
    if (typeof parsed.reason !== 'string') return undefined
    return {
      at: parsed.at,
      href: parsed.href,
      reason: parsed.reason,
    }
  } catch {
    return undefined
  }
}

function writeReloadMarker(marker: ReloadMarker): void {
  try {
    window.sessionStorage.setItem(
      CHUNK_RELOAD_STORAGE_KEY,
      JSON.stringify(marker)
    )
  } catch {
    // Session storage can be unavailable; still attempt the reload.
  }
}

function getRecoveryTargetHref(now: number): string {
  if (
    lastClickedNavigation &&
    now - lastClickedNavigation.at <= CLICK_TARGET_MAX_AGE_MS
  ) {
    return lastClickedNavigation.href
  }
  return window.location.href
}

function getFailureReason(error: unknown): string {
  const assetUrl = getStaticAssetUrl(error)
  if (assetUrl) return trimReason(assetUrl)
  if (typeof error === 'string') return trimReason(error)
  if (isPromiseRejectionEvent(error)) return getFailureReason(error.reason)
  if (isErrorEvent(error)) return trimReason(error.message)
  if (typeof error === 'object' && error !== null) {
    return trimReason(getObjectDiagnosticText(error))
  }
  return 'chunk-load-failure'
}

function trimReason(reason: string): string {
  const normalized = reason.replace(/\s+/g, ' ').trim()
  if (normalized.length === 0) return 'chunk-load-failure'
  return normalized.slice(0, REASON_MAX_LENGTH)
}

function textContainsChunkFailure(text: string): boolean {
  const normalized = text.toLowerCase()
  return (
    normalized.includes('chunkloaderror') ||
    (normalized.includes('loading chunk') &&
      normalized.includes('failed')) ||
    normalized.includes('failed to fetch dynamically imported module') ||
    normalized.includes('error loading dynamically imported module') ||
    normalized.includes('importing a module script failed') ||
    normalized.includes('unable to preload css')
  )
}

function isHtmlReturnedAsScriptError(
  message: string,
  assetUrl: string | undefined
): boolean {
  return message.includes("Unexpected token '<'") && isStaticAssetUrl(assetUrl)
}

function getObjectDiagnosticText(value: object): string {
  const record = value as Record<string, unknown>
  const candidates = [
    record.name,
    record.message,
    record.stack,
    record.request,
    record.src,
    record.href,
    record.filename,
  ]
  return candidates
    .filter((candidate): candidate is string => typeof candidate === 'string')
    .join(' ')
}

function getStaticAssetUrl(value: unknown): string | undefined {
  if (typeof value !== 'object' || value === null) return undefined
  if (isErrorEvent(value)) return value.filename || getStaticAssetUrl(value.error)
  if (isResourceLoadEvent(value)) return getEventTargetStaticAssetUrl(value)

  const record = value as Record<string, unknown>
  const candidates = [
    record.request,
    record.src,
    record.href,
    record.filename,
  ]
  return candidates.find(
    (candidate): candidate is string =>
      typeof candidate === 'string' && isStaticAssetUrl(candidate)
  )
}

function getEventTargetStaticAssetUrl(event: Event): string | undefined {
  const target = event.target
  if (isScriptElement(target) && isStaticAssetUrl(target.src)) return target.src
  if (isLinkElement(target) && isStaticAssetUrl(target.href)) return target.href
  return undefined
}

function isStaticAssetUrl(value: string | undefined): value is string {
  if (!value) return false
  try {
    const url = new URL(value, window.location.href)
    return (
      url.origin === window.location.origin &&
      /^\/static\/(js|css)\//.test(url.pathname)
    )
  } catch {
    return /^\/static\/(js|css)\//.test(value)
  }
}

function isPromiseRejectionEvent(value: unknown): value is PromiseRejectionEvent {
  return (
    typeof PromiseRejectionEvent !== 'undefined' &&
    value instanceof PromiseRejectionEvent
  )
}

function isErrorEvent(value: unknown): value is ErrorEvent {
  return typeof ErrorEvent !== 'undefined' && value instanceof ErrorEvent
}

function isResourceLoadEvent(value: unknown): value is Event {
  return typeof Event !== 'undefined' && value instanceof Event
}

function isScriptElement(value: EventTarget | null): value is HTMLScriptElement {
  return (
    typeof HTMLScriptElement !== 'undefined' &&
    value instanceof HTMLScriptElement
  )
}

function isLinkElement(value: EventTarget | null): value is HTMLLinkElement {
  return (
    typeof HTMLLinkElement !== 'undefined' && value instanceof HTMLLinkElement
  )
}

function isAnchorElement(value: Element | null): value is HTMLAnchorElement {
  return (
    typeof HTMLAnchorElement !== 'undefined' &&
    value instanceof HTMLAnchorElement
  )
}

function isPlainPrimaryClick(event: MouseEvent): boolean {
  return (
    event.button === 0 &&
    !event.metaKey &&
    !event.altKey &&
    !event.ctrlKey &&
    !event.shiftKey
  )
}

function findAnchor(target: EventTarget | null): HTMLAnchorElement | undefined {
  if (!(target instanceof Element)) return undefined
  const anchor = target.closest('a[href]')
  return isAnchorElement(anchor) ? anchor : undefined
}

function isSameOriginDocumentNavigation(anchor: HTMLAnchorElement): boolean {
  if (anchor.download) return false
  if (anchor.target && anchor.target.toLowerCase() !== '_self') return false

  const url = new URL(anchor.href, window.location.href)
  if (url.origin !== window.location.origin) return false
  return !['/api', '/v1', '/static', '/assets'].some((prefix) =>
    url.pathname.startsWith(prefix)
  )
}
