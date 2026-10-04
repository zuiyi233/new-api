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
import { type ReactNode, useEffect, useMemo, useState } from 'react'
import { AlertTriangle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Markdown } from '@/components/ui/markdown'
import { Textarea } from '@/components/ui/textarea'

export interface RiskChecklistItem {
  id: string
  label: string
}

type RequiredTextPart = {
  type: 'input' | 'static'
  text: string
  placeholder?: string
}

type NormalizedRequiredTextPart = RequiredTextPart & {
  inputIndex?: number
}

type RiskDetailItem = {
  label: string
  value: string
}

export interface RiskAcknowledgementDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  title?: string
  description?: ReactNode
  markdownContent?: string
  detailItems?: RiskDetailItem[]
  items?: string[]
  checklist?: string[] | RiskChecklistItem[]
  requiredText?: string
  requiredTextParts?: RequiredTextPart[]
  inputPrompt?: string
  inputPlaceholder?: string
  mismatchText?: string
  mismatchHint?: string
  cancelText?: string
  confirmText?: string
  destructive?: boolean
  isLoading?: boolean
  className?: string
  onConfirm: () => void
  onCancel?: () => void
}

function getRequiredTextRows(text: string) {
  return Math.max(1, Math.ceil(Array.from(text).length / 42))
}

export function RiskAcknowledgementDialog({
  open,
  onOpenChange,
  title,
  description,
  markdownContent,
  detailItems = [],
  items = [],
  checklist = [],
  requiredText = '',
  requiredTextParts = [],
  inputPrompt,
  inputPlaceholder,
  mismatchText,
  mismatchHint,
  cancelText,
  confirmText,
  destructive = true,
  isLoading = false,
  className,
  onConfirm,
  onCancel,
}: RiskAcknowledgementDialogProps) {
  const { t } = useTranslation()
  const [checkedItems, setCheckedItems] = useState<boolean[]>([])
  const [typedText, setTypedText] = useState('')
  const [typedTextParts, setTypedTextParts] = useState<string[]>([])

  const normalizedChecklist = useMemo(
    () =>
      checklist.map((item, index) =>
        typeof item === 'string'
          ? { id: `risk-check-${index}`, label: item }
          : item
      ),
    [checklist]
  )

  const normalizedRequiredTextParts = useMemo<NormalizedRequiredTextPart[]>(
    () =>
      requiredTextParts.reduce<NormalizedRequiredTextPart[]>(
        (accumulator, part) => {
          if (part.type === 'input') {
            return [
              ...accumulator,
              { ...part, inputIndex: accumulator.length },
            ]
          }
          return [...accumulator, part]
        },
        []
      ),
    [requiredTextParts]
  )

  const requiredTextInputCount = useMemo(
    () =>
      normalizedRequiredTextParts.filter((part) => part.type === 'input')
        .length,
    [normalizedRequiredTextParts]
  )

  const hasSegmentedRequiredText = requiredTextInputCount > 0
  const requiredTextToDisplay = hasSegmentedRequiredText
    ? normalizedRequiredTextParts.map((part) => part.text).join('')
    : requiredText

  useEffect(() => {
    if (!open) return
    setCheckedItems(Array(normalizedChecklist.length).fill(false))
    setTypedText('')
    setTypedTextParts(Array(requiredTextInputCount).fill(''))
  }, [open, normalizedChecklist.length, requiredTextInputCount])

  const allChecked = useMemo(() => {
    if (normalizedChecklist.length === 0) return true
    return (
      checkedItems.length === normalizedChecklist.length &&
      checkedItems.every(Boolean)
    )
  }, [checkedItems, normalizedChecklist.length])

  const typedMatched = useMemo(() => {
    if (hasSegmentedRequiredText) {
      return normalizedRequiredTextParts.every((part) => {
        if (part.type === 'static') return true
        return typedTextParts[part.inputIndex ?? 0]?.trim() === part.text.trim()
      })
    }
    if (!requiredText) return true
    return typedText.trim() === requiredText.trim()
  }, [
    hasSegmentedRequiredText,
    normalizedRequiredTextParts,
    requiredText,
    typedText,
    typedTextParts,
  ])

  const hasTypedRequiredText = hasSegmentedRequiredText
    ? typedTextParts.some((part) => part.trim() !== '')
    : typedText.length > 0

  const canConfirm = allChecked && typedMatched && !isLoading

  const handleChecklistChange = (index: number, checked: boolean) => {
    setCheckedItems((previous) => {
      const next = [...previous]
      next[index] = checked
      return next
    })
  }

  const handleTextPartChange = (index: number, value: string) => {
    setTypedTextParts((previous) => {
      const next = [...previous]
      next[index] = value
      return next
    })
  }

  const handleOpenChange = (nextOpen: boolean) => {
    if (!nextOpen) {
      onCancel?.()
    }
    onOpenChange(nextOpen)
  }

  return (
    <AlertDialog open={open} onOpenChange={handleOpenChange}>
      <AlertDialogContent
        className={cn(
          'flex max-h-[min(88dvh,760px)] w-[calc(100vw-1.5rem)] !max-w-[44rem] grid-rows-none flex-col gap-0 overflow-hidden !p-0 sm:w-[min(44rem,calc(100vw-3rem))]',
          className
        )}
      >
        <AlertDialogHeader className='shrink-0 px-4 pt-4 pb-3 text-left sm:px-6 sm:pt-6'>
          <AlertDialogTitle className='flex items-center gap-2'>
            <AlertTriangle className='h-5 w-5 text-destructive' />
            {title ?? t('Risk Acknowledgement')}
          </AlertDialogTitle>
          {description || markdownContent ? (
            <AlertDialogDescription
              render={<div />}
              className='mt-1 text-left leading-5'
            >
              {markdownContent ? (
                <div className='text-sm'>
                  <Markdown>{markdownContent}</Markdown>
                </div>
              ) : (
                description
              )}
            </AlertDialogDescription>
          ) : null}
        </AlertDialogHeader>

        <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-4 pb-4 sm:px-6'>
          {detailItems.length > 0 ? (
            <div className='space-y-1.5'>
              {detailItems.map((item, index) => (
                <div
                  key={`${item.label}-${index}`}
                  className='flex items-center justify-between rounded-md bg-muted px-3 py-1.5 text-sm'
                >
                  <span className='text-muted-foreground'>{item.label}</span>
                  <span className='font-medium'>{item.value}</span>
                </div>
              ))}
            </div>
          ) : null}

          {items.length > 0 ? (
            <ol className='border-border/70 bg-muted/30 text-foreground list-decimal space-y-2 rounded-lg border px-4 py-3 pl-8 text-sm leading-6 sm:px-5 sm:py-4 sm:pl-9'>
              {items.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ol>
          ) : null}

          {normalizedChecklist.length > 0 ? (
            <div className='border-border/70 bg-muted/30 space-y-3 rounded-lg border p-3 sm:p-4'>
              {normalizedChecklist.map((item, index) => (
                <div key={item.id} className='flex items-start gap-3'>
                  <Checkbox
                    id={item.id}
                    checked={checkedItems[index] ?? false}
                    onCheckedChange={(checked) =>
                      handleChecklistChange(index, checked === true)
                    }
                    className='mt-0.5'
                  />
                  <Label
                    htmlFor={item.id}
                    className='text-muted-foreground text-sm leading-5 font-normal'
                  >
                    {item.label}
                  </Label>
                </div>
              ))}
            </div>
          ) : null}

          {requiredTextToDisplay ? (
            <div className='border-destructive/30 bg-destructive/5 space-y-3 rounded-lg border p-3 sm:p-4'>
              <Label className='text-sm font-medium'>
                {inputPrompt ??
                  t('Please type "{{requiredText}}" to confirm', {
                    requiredText: requiredTextToDisplay,
                  })}
              </Label>
              <div className='bg-background border-border rounded-md border px-3 py-2 font-mono text-sm leading-6 break-words whitespace-pre-wrap'>
                {requiredTextToDisplay}
              </div>

              {hasSegmentedRequiredText ? (
                <div className='flex flex-col gap-2'>
                  {normalizedRequiredTextParts.map((part, index) =>
                    part.type === 'static' ? (
                      <span
                        key={`static-${index}`}
                        className='text-muted-foreground bg-background/70 border-border w-fit rounded-md border px-2 py-1.5 font-mono text-sm select-none'
                      >
                        {part.text}
                      </span>
                    ) : (
                      <Textarea
                        key={`input-${index}`}
                        value={typedTextParts[part.inputIndex ?? 0] ?? ''}
                        onChange={(event) =>
                          handleTextPartChange(
                            part.inputIndex ?? 0,
                            event.target.value
                          )
                        }
                        placeholder={
                          part.placeholder ??
                          part.text ??
                          inputPlaceholder ??
                          t('Type the confirmation text here')
                        }
                        rows={getRequiredTextRows(part.text)}
                        autoFocus={open && part.inputIndex === 0}
                        wrap='soft'
                        aria-invalid={hasTypedRequiredText && !typedMatched}
                        className='min-h-10 resize-none overflow-hidden font-mono text-sm leading-6'
                      />
                    )
                  )}
                </div>
              ) : (
                <Textarea
                  value={typedText}
                  onChange={(event) => setTypedText(event.target.value)}
                  placeholder={
                    inputPlaceholder ??
                    t('Type "{{requiredText}}" to confirm', {
                      requiredText: requiredTextToDisplay,
                    })
                  }
                  rows={getRequiredTextRows(requiredText)}
                  autoFocus={open}
                  wrap='soft'
                  aria-invalid={hasTypedRequiredText && !typedMatched}
                  className='min-h-16 resize-none overflow-hidden font-mono text-sm leading-6'
                />
              )}

              {hasTypedRequiredText && !typedMatched ? (
                <p className='text-destructive text-xs'>
                  {mismatchHint ??
                    mismatchText ??
                    t('The entered text does not match the required text.')}
                </p>
              ) : null}
            </div>
          ) : null}
        </div>

        <AlertDialogFooter className='mx-0 mb-0 shrink-0 rounded-b-xl border-t p-3 sm:p-4'>
          <AlertDialogCancel disabled={isLoading}>
            {cancelText ?? t('Cancel')}
          </AlertDialogCancel>
          <Button
            variant={destructive ? 'destructive' : 'default'}
            disabled={!canConfirm}
            onClick={onConfirm}
          >
            {confirmText ?? t('Confirm')}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
