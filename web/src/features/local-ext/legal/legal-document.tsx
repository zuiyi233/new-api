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
import { useQuery } from '@tanstack/react-query'
import {
  ArrowUpRight,
  BookOpenText,
  CalendarDays,
  FileWarning,
  ListChecks,
  Scale,
  ShieldCheck,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { HtmlContent } from '@/components/html-content'
import { PublicLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Markdown } from '@/components/ui/markdown'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import type { LegalDocumentResponse } from './types'

type LegalDocumentProps = {
  title: string
  queryKey: string
  fetchDocument: () => Promise<LegalDocumentResponse>
  emptyMessage: string
}

function isValidUrl(value: string) {
  try {
    const url = new URL(value)
    return url.protocol === 'http:' || url.protocol === 'https:'
  } catch {
    return false
  }
}

function isLikelyHtml(value: string) {
  return /<\/?[a-z][\s\S]*>/i.test(value)
}

const INTERNAL_LEGAL_HINT_MARKER = '后台配置时应作为'

function stripInternalLegalHints(content: string) {
  return content
    .split('\n')
    .filter((line) => !line.includes(INTERNAL_LEGAL_HINT_MARKER))
    .join('\n')
    .trim()
}

type LegalSection = {
  id: string
  title: string
  body: string
}

function slugifyHeading(value: string, index: number) {
  const normalized = value
    .trim()
    .toLowerCase()
    .replaceAll(/[^\p{L}\p{N}]+/gu, '-')
    .replaceAll(/^-+|-+$/g, '')

  return normalized || `section-${index + 1}`
}

function stripMarkdown(value: string) {
  return value
    .replaceAll(/^\s{0,3}#{1,6}\s+/gm, '')
    .replaceAll(/\*\*([^*]+)\*\*/g, '$1')
    .replaceAll(/`([^`]+)`/g, '$1')
    .replaceAll(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .trim()
}

function splitLegalMarkdown(rawContent: string, fallbackTitle: string) {
  const lines = rawContent.replaceAll('\r\n', '\n').split('\n')
  let documentTitle = fallbackTitle
  let titleIndex = -1

  const h1Index = lines.findIndex((line) => /^#\s+/.test(line.trim()))
  if (h1Index >= 0) {
    documentTitle = stripMarkdown(lines[h1Index].replace(/^#\s+/, ''))
    titleIndex = h1Index
  }

  const leadingLines = lines
    .slice(titleIndex + 1)
    .join('\n')
    .split(/\n(?=##\s+)/)[0]
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)

  const updatedText =
    leadingLines.find((line) =>
      /\u66f4\u65b0|\u6700\u540e\u66f4\u65b0|\u751f\u6548|updated|effective/i.test(
        line
      )
    ) ?? ''
  const introLines = leadingLines
    .filter((line) => line !== updatedText)
    .filter((line) => !line.startsWith('>'))
    .slice(0, 2)
  const sourceNote =
    leadingLines.find((line) => line.startsWith('>'))?.replace(/^>\s?/, '') ??
    ''

  const headingMatches = [...rawContent.matchAll(/^##\s+(.+)$/gm)]
  const sections: LegalSection[] = headingMatches.map((match, index) => {
    const start = match.index ?? 0
    const end = headingMatches[index + 1]?.index ?? rawContent.length
    const title = stripMarkdown(match[1] ?? `Section ${index + 1}`)
    const body = rawContent
      .slice(start, end)
      .replace(/^##\s+.+\n?/, '')
      .trim()

    return {
      id: slugifyHeading(title, index),
      title,
      body,
    }
  })

  return {
    documentTitle,
    updatedText,
    sourceNote,
    intro: introLines.join('\n\n'),
    sections,
  }
}

function getDocumentTone(queryKey: string) {
  if (queryKey.includes('refund')) {
    return {
      badgeKey: 'Refund Rules',
      icon: Scale,
      accentClass: 'from-rose-500/20 via-amber-500/10 to-transparent',
      chipClass:
        'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-900/50 dark:bg-rose-950/40 dark:text-rose-300',
    }
  }

  if (queryKey.includes('privacy')) {
    return {
      badgeKey: 'Privacy & Data',
      icon: ShieldCheck,
      accentClass: 'from-emerald-500/20 via-cyan-500/10 to-transparent',
      chipClass:
        'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-900/50 dark:bg-emerald-950/40 dark:text-emerald-300',
    }
  }

  if (queryKey.includes('usage')) {
    return {
      badgeKey: 'API Security',
      icon: ListChecks,
      accentClass: 'from-sky-500/20 via-indigo-500/10 to-transparent',
      chipClass:
        'border-sky-200 bg-sky-50 text-sky-700 dark:border-sky-900/50 dark:bg-sky-950/40 dark:text-sky-300',
    }
  }

  if (queryKey.includes('service')) {
    return {
      badgeKey: 'Upstream Notes',
      icon: ArrowUpRight,
      accentClass: 'from-violet-500/20 via-fuchsia-500/10 to-transparent',
      chipClass:
        'border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-900/50 dark:bg-violet-950/40 dark:text-violet-300',
    }
  }

  return {
    badgeKey: 'Terms of Service',
    icon: BookOpenText,
    accentClass: 'from-primary/20 via-amber-500/10 to-transparent',
    chipClass:
      'border-primary/20 bg-primary/10 text-primary dark:border-primary/30 dark:bg-primary/15',
  }
}

export function LegalDocument({
  title,
  queryKey,
  fetchDocument,
  emptyMessage,
}: LegalDocumentProps) {
  const { t } = useTranslation()
  const { data, isLoading } = useQuery({
    queryKey: [queryKey],
    queryFn: fetchDocument,
    staleTime: 10 * 60 * 1000,
  })

  const rawContent = data?.data?.trim() ?? ''
  const isUrl = rawContent.length > 0 && isValidUrl(rawContent)
  const isHtml = rawContent.length > 0 && !isUrl && isLikelyHtml(rawContent)
  const content =
    isUrl || isHtml ? rawContent : stripInternalLegalHints(rawContent)
  const hasContent = content.length > 0
  const success = data?.success ?? false
  const tone = getDocumentTone(queryKey)

  if (isLoading) {
    return (
      <PublicLayout>
        <div className='mx-auto max-w-6xl px-4 py-10 sm:px-6 lg:px-8'>
          <div className='space-y-6'>
            <Skeleton className='h-48 w-full rounded-2xl' />
            <div className='grid gap-6 lg:grid-cols-[240px_minmax(0,1fr)]'>
              <Skeleton className='hidden h-72 rounded-2xl lg:block' />
              <div className='space-y-4'>
                <Skeleton className='h-32 rounded-2xl' />
                <Skeleton className='h-32 rounded-2xl' />
                <Skeleton className='h-32 rounded-2xl' />
              </div>
            </div>
          </div>
        </div>
      </PublicLayout>
    )
  }

  if (!success || !hasContent) {
    return (
      <PublicLayout>
        <div className='mx-auto max-w-2xl py-12'>
          <Card className='border-dashed'>
            <CardHeader className='flex flex-row items-center gap-4'>
              <div className='bg-muted rounded-lg p-2'>
                <FileWarning className='text-muted-foreground h-5 w-5' />
              </div>
              <div className='space-y-1'>
                <CardTitle className='text-lg font-semibold'>{title}</CardTitle>
                <p className='text-muted-foreground text-sm'>
                  {data?.message || emptyMessage}
                </p>
              </div>
            </CardHeader>
          </Card>
        </div>
      </PublicLayout>
    )
  }

  if (isUrl) {
    return (
      <PublicLayout>
        <div className='mx-auto max-w-2xl px-4 py-12'>
          <Card className='overflow-hidden'>
            <div className={cn('h-2 bg-gradient-to-r', tone.accentClass)} />
            <CardHeader>
              <CardTitle>{title}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-4'>
              <p className='text-muted-foreground text-sm'>
                {t(
                  'The administrator configured an external link for this document.'
                )}
              </p>
              <Button
                render={
                  <a
                    href={rawContent}
                    target='_blank'
                    rel='noopener noreferrer'
                  />
                }
              >
                {t('View document')}
              </Button>
            </CardContent>
          </Card>
        </div>
      </PublicLayout>
    )
  }

  if (!isHtml) {
    return (
      <PublicLayout>
        <FormattedLegalDocument
          content={content}
          fallbackTitle={title}
          queryKey={queryKey}
        />
      </PublicLayout>
    )
  }

  return (
    <PublicLayout showMainContainer={false}>
      <HtmlContent
        content={rawContent}
        variant='isolated'
        className='legal-html-document'
      />
    </PublicLayout>
  )
}

function FormattedLegalDocument({
  content,
  fallbackTitle,
  queryKey,
}: {
  content: string
  fallbackTitle: string
  queryKey: string
}) {
  const { t } = useTranslation()
  const parsed = splitLegalMarkdown(content, fallbackTitle)
  const tone = getDocumentTone(queryKey)
  const Icon = tone.icon
  const hasSections = parsed.sections.length > 0
  const visibleSections = hasSections
    ? parsed.sections
    : [
        {
          id: 'document',
          title: parsed.documentTitle,
          body: content.replace(/^#\s+.+\n?/, '').trim(),
        },
      ]

  return (
    <div className='legal-document-page mx-auto max-w-6xl px-4 py-10 sm:px-6 lg:px-8'>
      <section className='bg-card relative overflow-hidden rounded-2xl border shadow-sm'>
        <div
          className={cn(
            'absolute inset-x-0 top-0 h-40 bg-gradient-to-br opacity-90',
            tone.accentClass
          )}
        />
        <div className='relative p-5 sm:p-8 lg:p-10'>
          <div className='mb-8 flex flex-wrap items-center gap-3'>
            <Badge variant='outline' className={tone.chipClass}>
              {t(tone.badgeKey)}
            </Badge>
            {parsed.updatedText && (
              <span className='text-muted-foreground inline-flex items-center gap-1.5 text-sm'>
                <CalendarDays className='h-4 w-4' />
                {stripMarkdown(parsed.updatedText)}
              </span>
            )}
          </div>

          <div className='grid gap-8 lg:grid-cols-[minmax(0,1fr)_280px] lg:items-end'>
            <div className='space-y-5'>
              <div className='bg-background/80 ring-border/70 flex h-14 w-14 items-center justify-center rounded-2xl shadow-sm ring-1 backdrop-blur'>
                <Icon className='text-primary h-7 w-7' />
              </div>
              <div className='space-y-4'>
                <h1 className='max-w-3xl text-3xl font-semibold tracking-tight sm:text-4xl lg:text-5xl'>
                  {parsed.documentTitle}
                </h1>
                {parsed.intro && (
                  <p className='text-muted-foreground max-w-3xl text-base leading-7 sm:text-lg'>
                    {stripMarkdown(parsed.intro)}
                  </p>
                )}
              </div>
            </div>

            <div className='bg-background/75 ring-border/70 rounded-2xl p-4 shadow-sm ring-1 backdrop-blur'>
              <div className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
                {t('Reading Structure')}
              </div>
              <div className='mt-3 grid grid-cols-2 gap-3'>
                <div>
                  <div className='text-2xl font-semibold'>
                    {visibleSections.length}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t('Sections')}
                  </div>
                </div>
                <div>
                  <div className='text-2xl font-semibold'>
                    {Math.max(1, Math.ceil(content.length / 900))}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t('Minutes')}
                  </div>
                </div>
              </div>
            </div>
          </div>

          {parsed.sourceNote && (
            <div className='bg-background/80 text-muted-foreground ring-border/70 mt-8 rounded-xl px-4 py-3 text-sm leading-6 ring-1 backdrop-blur'>
              {stripMarkdown(parsed.sourceNote)}
            </div>
          )}
        </div>
      </section>

      <div className='mt-8 grid gap-6 lg:grid-cols-[260px_minmax(0,1fr)] lg:items-start'>
        <aside className='hidden lg:block'>
          <nav className='bg-card sticky top-24 rounded-2xl border p-4 shadow-sm'>
            <div className='mb-3 flex items-center gap-2 text-sm font-semibold'>
              <ListChecks className='h-4 w-4' />
              {t('Table of Contents')}
            </div>
            <ol className='space-y-1'>
              {visibleSections.map((section, index) => (
                <li key={section.id}>
                  <a
                    href={`#${section.id}`}
                    className='text-muted-foreground hover:bg-muted hover:text-foreground flex gap-2 rounded-lg px-2 py-2 text-sm transition-colors'
                  >
                    <span className='text-xs tabular-nums'>
                      {String(index + 1).padStart(2, '0')}
                    </span>
                    <span className='line-clamp-2'>{section.title}</span>
                  </a>
                </li>
              ))}
            </ol>
          </nav>
        </aside>

        <main className='space-y-5'>
          {visibleSections.map((section, index) => (
            <section
              id={section.id}
              key={section.id}
              className='bg-card scroll-mt-24 rounded-2xl border p-5 shadow-sm transition-all duration-300 hover:-translate-y-0.5 hover:shadow-md sm:p-7'
            >
              <div className='mb-4 flex items-start gap-4'>
                <div
                  className={cn(
                    'flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border text-sm font-semibold',
                    tone.chipClass
                  )}
                >
                  {index + 1}
                </div>
                <h2 className='text-xl font-semibold tracking-tight sm:text-2xl'>
                  {section.title}
                </h2>
              </div>
              <Markdown className='legal-markdown-content prose-neutral dark:prose-invert max-w-none'>
                {section.body}
              </Markdown>
            </section>
          ))}
        </main>
      </div>
    </div>
  )
}
