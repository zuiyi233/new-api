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
import { FileDown } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { api } from '@/lib/api'
import { formatTimestampToDate } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'

import { downloadTextAsFile } from '../lib/download'

type UsageRecord = {
  id?: number
  user_id: number
  username: string
  used_at: number
  ip: string
  notes: string
}

type CodeUsageDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  record: {
    id: number
    name: string
    code: string
    plan_id?: number
  } | null
  apiBasePath: string
}

const SKELETON_KEYS = [
  'usage-skeleton-1',
  'usage-skeleton-2',
  'usage-skeleton-3',
  'usage-skeleton-4',
  'usage-skeleton-5',
]

const EMPTY_USAGES: UsageRecord[] = []

function getUsageQueryKey(apiBasePath: string): string {
  if (apiBasePath === '/api/registration-code') return 'registration_code_id'
  if (apiBasePath === '/api/subscription-code') return 'subscription_code_id'
  return 'code_id'
}

export function CodeUsageDialog(props: CodeUsageDialogProps) {
  const { t } = useTranslation()
  const usageQueryKey = getUsageQueryKey(props.apiBasePath)
  const recordId = props.record?.id

  const { data, isFetching } = useQuery({
    queryKey: ['local-ext', 'code-usage', props.apiBasePath, recordId],
    queryFn: async () => {
      if (!recordId) return EMPTY_USAGES
      const res = await api.get(
        `${props.apiBasePath}/usage?${usageQueryKey}=${recordId}&p=1&page_size=100`
      )
      const payload = res.data as {
        success?: boolean
        message?: string
        data?: { items?: UsageRecord[] } | UsageRecord[]
      }
      if (!payload?.success) {
        throw createServerError(payload, t('Failed to load usage records'))
      }
      const result = payload.data
      if (Array.isArray(result)) {
        return result
      }
      if (result && Array.isArray(result.items)) {
        return result.items
      }
      return EMPTY_USAGES
    },
    enabled: props.open && Boolean(recordId),
  })

  const usages = data ?? EMPTY_USAGES

  const handleExport = () => {
    if (!usages.length) {
      toast.error(t('No usage records to export'))
      return
    }
    const headers = ['user_id', 'username', 'used_at', 'ip', 'notes']
    const rows = [
      headers.join(','),
      ...usages.map((item) =>
        headers
          .map((key) => {
            let value: unknown = item[key as keyof UsageRecord] ?? ''
            if (key === 'used_at') {
              value = formatTimestampToDate(item.used_at)
            }
            return `"${String(value).replaceAll('"', '""')}"`
          })
          .join(',')
      ),
    ]
    downloadTextAsFile(
      rows.join('\n'),
      `${props.apiBasePath.replaceAll('/', '-')}-usage.csv`
    )
    toast.success(t('Usage records exported'))
  }

  let recordBadge = '-'
  if (props.record?.plan_id) {
    recordBadge = `#${props.record.plan_id}`
  }

  let content: ReactNode
  if (isFetching) {
    content = (
      <div className='mt-4 space-y-2'>
        {SKELETON_KEYS.map((key) => (
          <Skeleton key={key} className='h-8 w-full' />
        ))}
      </div>
    )
  } else if (usages.length === 0) {
    content = (
      <p className='text-muted-foreground mt-4 py-8 text-center text-sm'>
        {t('No usage records')}
      </p>
    )
  } else {
    content = (
      <div className='mt-4 max-h-[400px] overflow-auto rounded-md border'>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('User ID')}</TableHead>
              <TableHead>{t('Username')}</TableHead>
              <TableHead>{t('Used At')}</TableHead>
              <TableHead>IP</TableHead>
              <TableHead>{t('Notes')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {usages.map((item) => (
              <TableRow
                key={`${item.id ?? ''}-${item.user_id}-${item.used_at}-${item.ip}`}
              >
                <TableCell>{item.user_id}</TableCell>
                <TableCell>{item.username || '-'}</TableCell>
                <TableCell>
                  {item.used_at ? formatTimestampToDate(item.used_at) : '-'}
                </TableCell>
                <TableCell className='font-mono text-xs'>
                  {item.ip || '-'}
                </TableCell>
                <TableCell className='max-w-[150px] truncate text-xs'>
                  {item.notes || '-'}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    )
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Usage Records')}
      contentClassName='sm:max-w-3xl'
    >
      <div className='flex flex-wrap items-center gap-2'>
        <Badge variant='secondary'>{props.record?.name || '-'}</Badge>
        <Badge variant='outline'>{recordBadge}</Badge>
        <Badge variant='outline' className='font-mono'>
          {props.record?.code
            ? `${String(props.record.code).slice(0, 12)}...`
            : '-'}
        </Badge>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          onClick={handleExport}
          disabled={!usages.length}
        >
          <FileDown className='mr-1 h-3 w-3' />
          {t('Export CSV')}
        </Button>
      </div>

      {content}
    </Dialog>
  )
}
