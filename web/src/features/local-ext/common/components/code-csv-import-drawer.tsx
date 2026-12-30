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
import { type ChangeEvent, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { api } from '@/lib/api'

import {
  CODE_IMPORT_TEMPLATES,
  type CodeImportTemplateKey,
} from '../lib/code-import-template'
import { downloadTextAsFile } from '../lib/download'

type CodeImportRowError = {
  row?: number
  message?: string
}

type CodeImportPreviewResult = {
  code_type?: string
  file_name?: string
  batch_no?: string
  headers?: string[]
  preview_rows?: Record<string, string>[]
  total_rows?: number
  valid_rows?: number
  invalid_rows?: number
  errors?: CodeImportRowError[]
}

type CodeImportCommitResult = {
  total_rows?: number
  success_count?: number
  failed_count?: number
  errors?: CodeImportRowError[]
  created_codes?: string[]
}

type CodeCsvImportDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  onImported: () => void
  apiBasePath: string
  templateKey: CodeImportTemplateKey
}

export function CodeCsvImportDrawer(props: CodeCsvImportDrawerProps) {
  const { t } = useTranslation()
  const inputRef = useRef<HTMLInputElement>(null)
  const [fileName, setFileName] = useState('')
  const [csvContent, setCsvContent] = useState('')
  const [previewResult, setPreviewResult] =
    useState<CodeImportPreviewResult | null>(null)
  const [previewLoading, setPreviewLoading] = useState(false)
  const [importLoading, setImportLoading] = useState(false)

  const template = CODE_IMPORT_TEMPLATES[props.templateKey]

  const resetState = () => {
    setFileName('')
    setCsvContent('')
    setPreviewResult(null)
    if (inputRef.current) {
      inputRef.current.value = ''
    }
  }

  const handleClose = () => {
    resetState()
    props.onOpenChange(false)
  }

  const handleSelectFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    if (!file) return
    try {
      const text = await file.text()
      setFileName(file.name || '')
      setCsvContent(text || '')
      setPreviewResult(null)
    } catch {
      toast.error(t('Failed to read CSV file'))
    }
  }

  const handlePreview = async () => {
    if (!csvContent.trim()) {
      toast.error(t('Please select a CSV file first'))
      return
    }
    setPreviewLoading(true)
    try {
      const res = await api.post(`${props.apiBasePath}/import/preview`, {
        file_name: fileName,
        csv_content: csvContent,
      })
      const payload = res.data as {
        success?: boolean
        message?: string
        data?: CodeImportPreviewResult
      }
      if (!payload?.success) {
        toast.error(payload?.message || t('Preview validation failed'))
        return
      }
      setPreviewResult(payload.data ?? null)
      toast.success(t('Preview validation completed'))
    } catch (error) {
      toast.error(
        error instanceof Error
          ? error.message
          : t('Preview validation failed')
      )
    } finally {
      setPreviewLoading(false)
    }
  }

  const handleImport = async () => {
    if (!previewResult) {
      toast.error(t('Please run preview validation first'))
      return
    }
    if (Number(previewResult.valid_rows || 0) <= 0) {
      toast.error(t('No valid data to import'))
      return
    }
    setImportLoading(true)
    try {
      const res = await api.post(`${props.apiBasePath}/import`, {
        file_name: fileName,
        csv_content: csvContent,
      })
      const payload = res.data as {
        success?: boolean
        message?: string
        data?: CodeImportCommitResult
      }
      if (!payload?.success) {
        toast.error(payload?.message || t('Import failed'))
        return
      }
      toast.success(
        t('Import completed: {{success}} succeeded, {{failed}} failed', {
          success: Number(payload.data?.success_count || 0),
          failed: Number(payload.data?.failed_count || 0),
        })
      )
      props.onImported()
      handleClose()
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('Import failed')
      )
    } finally {
      setImportLoading(false)
    }
  }

  const handleDownloadTemplate = () => {
    if (!template.columns.length) {
      toast.error(t('No CSV template configured'))
      return
    }
    const csvCell = (value: unknown) =>
      `"${String(value ?? '').replaceAll('"', '""')}"`
    const headerRow = template.columns.map((col) => csvCell(col)).join(',')
    const dataRows = template.rows.map((row) => {
      const record = row as Record<string, unknown>
      return template.columns
        .map((col) => csvCell(record[col]))
        .join(',')
    })
    downloadTextAsFile([headerRow, ...dataRows].join('\n'), template.fileName)
    toast.success(t('CSV template downloaded'))
  }

  const previewHeaders = previewResult?.headers ?? []

  const previewEntries = useMemo(() => {
    const rows = previewResult?.preview_rows ?? []
    const headers = previewResult?.headers ?? []
    return rows.slice(0, 20).map((row, index) => ({
      key: `${index}-${headers
        .map((header) => String(row[header] ?? ''))
        .join('|')}`,
      row,
    }))
  }, [previewResult])

  const errorEntries = useMemo(
    () =>
      (previewResult?.errors ?? []).map((error, index) => ({
        key: `${index}-${String(error.row ?? '')}-${String(error.message ?? '')}`,
        error,
      })),
    [previewResult]
  )

  const templateHeaderText = template.columns.join(', ')

  return (
    <Sheet open={props.open} onOpenChange={(open) => !open && handleClose()}>
      <SheetContent className='flex h-dvh w-full flex-col gap-0 overflow-hidden p-0 sm:max-w-[900px]'>
        <SheetHeader className='border-b px-4 py-3 text-start sm:px-6 sm:py-4'>
          <SheetTitle>{t('Import CSV')}</SheetTitle>
          <SheetDescription>
            {t(
              'Select a local CSV file, run preview validation, then confirm import.'
            )}
          </SheetDescription>
        </SheetHeader>

        <div className='flex-1 overflow-y-auto px-4 py-4 sm:px-6'>
          <div className='flex flex-col gap-4'>
            <input
              ref={inputRef}
              type='file'
              accept='.csv,text/csv'
              className='hidden'
              onChange={handleSelectFile}
            />

            <div className='flex flex-wrap items-center gap-2'>
              <Button
                type='button'
                variant='outline'
                onClick={() => inputRef.current?.click()}
              >
                {t('Select CSV File')}
              </Button>
              <Button
                type='button'
                variant='ghost'
                onClick={handleDownloadTemplate}
              >
                {t('Download Template')}
              </Button>
              {fileName ? (
                <Badge variant='secondary'>{fileName}</Badge>
              ) : (
                <span className='text-muted-foreground text-sm'>
                  {t('No file selected')}
                </span>
              )}
            </div>

            <div className='rounded-lg border border-blue-200 bg-blue-50 px-3 py-2 text-sm text-blue-700 dark:border-blue-800 dark:bg-blue-950 dark:text-blue-300'>
              <div className='mb-1 font-medium'>
                {t('Import Instructions')}
              </div>
              <div>
                {t(
                  'Select a local CSV file, then run preview validation. The system will auto-detect headers and validate importable rows. Confirm import after verification.'
                )}
              </div>
              {templateHeaderText ? (
                <div className='mt-2 break-all'>
                  <strong>{t('Recommended Headers')}</strong>:{' '}
                  {templateHeaderText}
                </div>
              ) : null}
            </div>

            {previewResult ? (
              <>
                <div className='flex flex-wrap gap-2'>
                  {previewResult.batch_no ? (
                    <Badge variant='secondary'>
                      {t('Batch')}: {String(previewResult.batch_no)}
                    </Badge>
                  ) : null}
                  <Badge variant='outline'>
                    {t('Total Rows')}: {Number(previewResult.total_rows || 0)}
                  </Badge>
                  <Badge variant='secondary'>
                    {t('Valid Rows')}: {Number(previewResult.valid_rows || 0)}
                  </Badge>
                  <Badge variant='destructive'>
                    {t('Invalid Rows')}:{' '}
                    {Number(previewResult.invalid_rows || 0)}
                  </Badge>
                </div>

                <div>
                  <h4 className='mb-2 text-sm font-semibold'>
                    {t('Preview (first 20 rows)')}
                  </h4>
                  {previewEntries.length === 0 ? (
                    <p className='text-muted-foreground text-sm'>
                      {t('No preview data available')}
                    </p>
                  ) : (
                    <div className='rounded-md border'>
                      <Table>
                        <TableHeader>
                          <TableRow>
                            {previewHeaders.map((header) => (
                              <TableHead key={header}>{header}</TableHead>
                            ))}
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {previewEntries.map((entry) => (
                            <TableRow key={entry.key}>
                              {previewHeaders.map((header) => (
                                <TableCell key={header}>
                                  {String(entry.row[header] ?? '-')}
                                </TableCell>
                              ))}
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </div>
                  )}
                </div>

                <div>
                  <h4 className='mb-2 text-sm font-semibold'>
                    {t('Validation Errors')}
                  </h4>
                  {errorEntries.length === 0 ? (
                    <p className='text-sm text-green-600'>
                      {t('Preview validation passed, no errors')}
                    </p>
                  ) : (
                    <div className='rounded-md border'>
                      <Table>
                        <TableHeader>
                          <TableRow>
                            <TableHead className='w-[100px]'>
                              {t('Row')}
                            </TableHead>
                            <TableHead>{t('Error Message')}</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {errorEntries.map((entry) => (
                            <TableRow key={entry.key}>
                              <TableCell>
                                {String(entry.error.row ?? '-')}
                              </TableCell>
                              <TableCell className='text-red-600'>
                                {String(entry.error.message ?? '-')}
                              </TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </div>
                  )}
                </div>
              </>
            ) : (
              <div className='text-muted-foreground flex flex-col items-center justify-center py-8'>
                <p>{t('Please select a CSV file and run preview validation')}</p>
              </div>
            )}
          </div>
        </div>

        <SheetFooter className='border-t px-4 py-3 sm:px-6'>
          <SheetClose render={<Button variant='outline' type='button' />}>
            {t('Cancel')}
          </SheetClose>
          <Button
            type='button'
            variant='outline'
            onClick={() => {
              void handlePreview()
            }}
            disabled={previewLoading || !csvContent}
          >
            {previewLoading ? t('Validating...') : t('Preview')}
          </Button>
          <Button
            type='button'
            onClick={() => {
              void handleImport()
            }}
            disabled={
              importLoading ||
              !previewResult ||
              Number(previewResult?.valid_rows || 0) <= 0
            }
          >
            {importLoading ? t('Importing...') : t('Confirm Import')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
