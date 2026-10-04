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
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
} from 'react'
import { ChevronLeft, ChevronRight, Megaphone } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { getAnnouncementColorClass } from '@/lib/colors'
import { formatDateTimeObject } from '@/lib/time'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  BASE_ROTATE_INTERVAL_MS,
  CHAR_ROTATE_INTERVAL_MS,
  DEFAULT_ROW_HEIGHT_PX,
  DEFAULT_SPEED_MS,
  DEFAULT_VISIBLE_ROWS,
  MAX_ROTATE_INTERVAL_MS,
  MAX_ROW_HEIGHT_PX,
  MAX_SPEED_MS,
  MAX_VISIBLE_ROWS,
  MIN_ROTATE_INTERVAL_MS,
  MIN_ROW_HEIGHT_PX,
  MIN_SPEED_MS,
  MIN_VISIBLE_ROWS,
} from './announcement-rotator-constants'

export interface AnnouncementRotatorItem {
  id?: number | string
  type?: string
  content?: string
  extra?: string
  publishDate?: string | Date
}

interface AnnouncementRotatorProps {
  announcements: AnnouncementRotatorItem[]
  onOpenAnnouncements: () => void
  className?: string
  heightPx?: number
  visibleCount?: number
  speedMs?: number
}

let announcementRotatorStyleInjected = false

function clampInteger(
  value: number,
  min: number,
  max: number,
  fallback: number
) {
  if (!Number.isFinite(value)) {
    return fallback
  }
  return Math.min(max, Math.max(min, Math.round(value)))
}

function getPreviewText(content: string): string {
  if (!content) return ''

  return content
    .replace(/<[^>]*>/g, ' ')
    .replace(/!\[.*?\]\(.*?\)/g, ' ')
    .replace(/\[(.*?)\]\(.*?\)/g, '$1')
    .replace(/[`#>*_~]/g, '')
    .replace(/\s+/g, ' ')
    .trim()
}

function toValidDate(value?: string | Date): Date | null {
  if (!value) return null
  const date = value instanceof Date ? value : new Date(value)
  return Number.isNaN(date.getTime()) ? null : date
}

function getRotateDurationMs(previewText: string, customMs?: number): number {
  if (typeof customMs === 'number' && Number.isFinite(customMs)) {
    const configuredMs = clampInteger(
      customMs,
      MIN_SPEED_MS,
      MAX_SPEED_MS,
      DEFAULT_SPEED_MS
    )
    return Math.max(
      configuredMs,
      BASE_ROTATE_INTERVAL_MS + previewText.length * CHAR_ROTATE_INTERVAL_MS
    )
  }

  const preferredMs =
    BASE_ROTATE_INTERVAL_MS + previewText.length * CHAR_ROTATE_INTERVAL_MS

  return Math.max(
    MIN_ROTATE_INTERVAL_MS,
    Math.min(MAX_ROTATE_INTERVAL_MS, preferredMs)
  )
}

function getRowFontSizePx(rowHeight: number): number {
  return clampInteger(rowHeight * 0.48, 12, 24, 15)
}

function getIconSizePx(rowHeight: number): number {
  return clampInteger(rowHeight * 0.48, 14, 24, 16)
}

function getDotSizePx(rowHeight: number): number {
  return clampInteger(rowHeight * 0.22, 6, 12, 7)
}

type MarqueeState = 'off' | 'paused' | 'running'

function getMarqueeStyle(
  rotateDurationMs: number,
  iteration: string,
  state: MarqueeState
): CSSProperties {
  if (state === 'off') {
    return {}
  }
  const animation = `announcement-rotator-marquee ${rotateDurationMs}ms linear ${iteration}`
  if (state === 'paused') {
    return {
      animation,
      animationPlayState: 'paused',
    }
  }
  return {
    animation,
    willChange: 'transform',
  }
}

export function AnnouncementRotator({
  announcements,
  onOpenAnnouncements,
  className,
  heightPx,
  visibleCount,
  speedMs,
}: AnnouncementRotatorProps) {
  const { t } = useTranslation()
  const [activeIndex, setActiveIndex] = useState(0)
  const [movementSeq, setMovementSeq] = useState(0)
  const [prefersReducedMotion, setPrefersReducedMotion] = useState(() => {
    if (typeof window === 'undefined') return false
    return window.matchMedia('(prefers-reduced-motion: reduce)').matches
  })
  const [needsAnimation, setNeedsAnimation] = useState(true)
  const [isPageVisible, setIsPageVisible] = useState(true)
  const [isInView, setIsInView] = useState(true)
  const [fontReadyTick, setFontReadyTick] = useState(0)

  const rootRef = useRef<HTMLDivElement>(null)
  const textAreaRefs = useRef<(HTMLSpanElement | null)[]>([])
  const measureRefs = useRef<(HTMLSpanElement | null)[]>([])

  useEffect(() => {
    if (announcementRotatorStyleInjected || typeof document === 'undefined') {
      return
    }
    const styleEl = document.createElement('style')
    styleEl.id = 'announcement-rotator-keyframes'
    styleEl.textContent = `
      @keyframes announcement-rotator-marquee {
        0% { transform: translateX(100%); }
        100% { transform: translateX(-100%); }
      }
    `
    document.head.appendChild(styleEl)
    announcementRotatorStyleInjected = true
  }, [])

  useEffect(() => {
    if (typeof window === 'undefined') return
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const handleChange = () => setPrefersReducedMotion(mq.matches)
    handleChange()
    mq.addEventListener('change', handleChange)
    return () => mq.removeEventListener('change', handleChange)
  }, [])

  useEffect(() => {
    if (typeof document === 'undefined') return
    const handleVisibility = () => setIsPageVisible(!document.hidden)
    document.addEventListener('visibilitychange', handleVisibility)
    return () =>
      document.removeEventListener('visibilitychange', handleVisibility)
  }, [])

  useEffect(() => {
    if (!rootRef.current || typeof IntersectionObserver === 'undefined') return
    const observer = new IntersectionObserver(
      ([entry]) => setIsInView(entry.isIntersecting),
      { threshold: 0 }
    )
    observer.observe(rootRef.current)
    return () => observer.disconnect()
  }, [])

  const items = useMemo(() => {
    return announcements
      .map((item) => {
        const fallback = (item?.extra || '').trim()
        const content = ((item?.content as string) || '').trim()
        const preview = getPreviewText(content || fallback)
        return {
          ...item,
          preview,
        }
      })
      .filter((item) => item.preview.length > 0)
  }, [announcements])

  useEffect(() => {
    if (items.length === 0) {
      setActiveIndex(0)
      setMovementSeq(0)
      return
    }
    if (activeIndex >= items.length) {
      setActiveIndex(0)
      setMovementSeq((s) => s + 1)
    }
  }, [items.length, activeIndex])

  const rowHeight = clampInteger(
    heightPx ?? DEFAULT_ROW_HEIGHT_PX,
    MIN_ROW_HEIGHT_PX,
    MAX_ROW_HEIGHT_PX,
    DEFAULT_ROW_HEIGHT_PX
  )
  const configuredVisibleCount = clampInteger(
    visibleCount ?? DEFAULT_VISIBLE_ROWS,
    MIN_VISIBLE_ROWS,
    MAX_VISIBLE_ROWS,
    DEFAULT_VISIBLE_ROWS
  )
  const effectiveVisibleCount =
    items.length > 0 ? Math.min(configuredVisibleCount, items.length) : 0
  const rotatorSpeedMs = clampInteger(
    speedMs ?? DEFAULT_SPEED_MS,
    MIN_SPEED_MS,
    MAX_SPEED_MS,
    DEFAULT_SPEED_MS
  )

  useEffect(() => {
    if (typeof document === 'undefined' || typeof window === 'undefined') {
      return
    }
    document.fonts.ready.then(() => setFontReadyTick((t) => t + 1))
  }, [])

  useLayoutEffect(() => {
    if (
      typeof document === 'undefined' ||
      typeof ResizeObserver === 'undefined'
    ) {
      return
    }
    const updateOverflow = () => {
      let anyOverflow = false
      for (let i = 0; i < effectiveVisibleCount; i++) {
        const textArea = textAreaRefs.current[i]
        const measure = measureRefs.current[i]
        if (textArea && measure && measure.scrollWidth > textArea.clientWidth) {
          anyOverflow = true
          break
        }
      }
      setNeedsAnimation(anyOverflow)
    }
    updateOverflow()
    const observer = new ResizeObserver(updateOverflow)
    if (rootRef.current) observer.observe(rootRef.current)
    return () => observer.disconnect()
  }, [items, effectiveVisibleCount, activeIndex, rowHeight, fontReadyTick])

  if (items.length === 0) {
    return null
  }

  const visibleItems = Array.from(
    { length: effectiveVisibleCount },
    (_, index) => {
      return items[(activeIndex + index) % items.length]
    }
  )

  const showControls = items.length > effectiveVisibleCount
  const firstPreview = visibleItems[0]?.preview || ''
  const rotateDurationMs = getRotateDurationMs(firstPreview, rotatorSpeedMs)
  const marqueeIteration = showControls ? '1' : 'infinite'
  const showTime = effectiveVisibleCount === 1
  const currentDate = toValidDate(visibleItems[0]?.publishDate)
  const timeText = currentDate ? formatDateTimeObject(currentDate) : ''

  const isVisible = isPageVisible && isInView
  const marqueeState: MarqueeState =
    needsAnimation && !prefersReducedMotion
      ? isVisible
        ? 'running'
        : 'paused'
      : 'off'
  const marqueeActive = marqueeState === 'running'

  const handleNext = () => {
    setActiveIndex((prev) => (prev + 1) % items.length)
    setMovementSeq((s) => s + 1)
  }

  const handlePrev = () => {
    setActiveIndex((prev) => (prev - 1 + items.length) % items.length)
    setMovementSeq((s) => s + 1)
  }

  // Reduced-motion users still need to reach every announcement: rotate with a
  // discrete timer instead of the CSS marquee (no motion).
  useEffect(() => {
    if (!prefersReducedMotion || !showControls || !isVisible) {
      return
    }
    const timer = window.setInterval(
      handleNext,
      getRotateDurationMs(firstPreview, rotatorSpeedMs)
    )
    return () => window.clearInterval(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    prefersReducedMotion,
    showControls,
    isVisible,
    items.length,
    firstPreview,
    rotatorSpeedMs,
  ])

  const rowStyle: CSSProperties = {
    height: `${rowHeight}px`,
  }
  const fontSizePx = getRowFontSizePx(rowHeight)
  const iconSizePx = getIconSizePx(rowHeight)
  const dotSizePx = getDotSizePx(rowHeight)
  const buttonStyle: CSSProperties = {
    fontSize: `${fontSizePx}px`,
    lineHeight: `${Math.max(fontSizePx + 4, Math.round(rowHeight * 0.72))}px`,
  }
  const iconStyle: CSSProperties = {
    width: `${iconSizePx}px`,
    height: `${iconSizePx}px`,
  }
  const dotStyle: CSSProperties = {
    width: `${dotSizePx}px`,
    height: `${dotSizePx}px`,
  }
  const marqueeStyle = getMarqueeStyle(
    rotateDurationMs,
    marqueeIteration,
    marqueeState
  )

  return (
    <div
      ref={rootRef}
      className={cn(
        'bg-muted/45 border-border/60 flex items-center gap-1 rounded-md border px-1.5 py-1',
        className
      )}
      role='region'
      aria-label={t('System Announcements')}
    >
      <button
        type='button'
        className='hover:text-foreground focus-visible:ring-ring/50 flex min-w-0 flex-1 items-center gap-2 rounded-sm px-1.5 text-left font-medium transition-colors outline-none focus-visible:ring-2'
        style={buttonStyle}
        onClick={onOpenAnnouncements}
      >
        <Megaphone
          className='text-muted-foreground shrink-0 self-start pt-0.5'
          style={iconStyle}
        />
        <div className='flex min-w-0 flex-1 flex-col gap-1'>
          {visibleItems.map((item, rowIndex) => (
            <div
              key={`announcement-${movementSeq}-${rowIndex}-${item.id ?? item.preview}`}
              className='flex min-w-0 items-center gap-2'
              style={rowStyle}
              title={item.preview}
            >
              <span
                className={cn(
                  'inline-block shrink-0 rounded-full',
                  getAnnouncementColorClass(item.type)
                )}
                style={dotStyle}
              />
              <span
                ref={(el) => {
                  textAreaRefs.current[rowIndex] = el
                }}
                className='relative flex h-full min-w-0 flex-1 items-center overflow-hidden'
              >
                <span
                  ref={(el) => {
                    measureRefs.current[rowIndex] = el
                  }}
                  aria-hidden
                  className='pointer-events-none invisible absolute top-0 left-0 whitespace-nowrap'
                >
                  {item.preview}
                </span>
                {marqueeActive ? (
                  <span className='absolute right-0 flex h-full items-center whitespace-nowrap'>
                    <span
                      className='inline-block whitespace-nowrap'
                      style={marqueeStyle}
                      onAnimationEnd={
                        showControls && rowIndex === 0 ? handleNext : undefined
                      }
                    >
                      {item.preview}
                    </span>
                  </span>
                ) : (
                  <span className='block min-w-0 truncate'>{item.preview}</span>
                )}
              </span>
            </div>
          ))}
        </div>
        {showTime && timeText ? (
          <time
            className='text-muted-foreground hidden shrink-0 lg:inline'
            style={{ fontSize: `${Math.max(11, fontSizePx - 2)}px` }}
          >
            {timeText}
          </time>
        ) : null}
      </button>

      {showControls ? (
        <div className='ms-1 flex shrink-0 items-center gap-0.5 self-start pt-0.5'>
          <Button
            type='button'
            variant='ghost'
            size='icon-xs'
            onClick={handlePrev}
            aria-label={t('Previous')}
          >
            <ChevronLeft className='size-3' />
          </Button>
          <Button
            type='button'
            variant='ghost'
            size='icon-xs'
            onClick={handleNext}
            aria-label={t('Next')}
          >
            <ChevronRight className='size-3' />
          </Button>
        </div>
      ) : null}
    </div>
  )
}
