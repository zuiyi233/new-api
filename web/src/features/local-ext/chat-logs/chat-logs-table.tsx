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
import { Check, Copy, Eye, RefreshCw, Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { formatTimestampToDate } from '@/lib/format'

import { getChatLogs } from './api'
import type { ChatLog } from './types'

const DEFAULT_PAGE_SIZE = 20

function BodyPreview({ label, body }: { label: string; body: string }) {
  const { t } = useTranslation()
  const { copiedText, copyToClipboard } = useCopyToClipboard({ notify: false })
  const text = body || ''

  return (
    <div className='space-y-2'>
      <div className='flex items-center justify-between gap-2'>
        <Label className='text-sm font-semibold'>{label}</Label>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          className='h-8 w-8 p-0'
          onClick={() => copyToClipboard(text)}
          title={t('Copy to clipboard')}
          disabled={!text}
        >
          {copiedText === text && text ? (
            <Check className='size-4 text-green-600' />
          ) : (
            <Copy className='size-4' />
          )}
        </Button>
      </div>
      <pre className='bg-muted/50 max-h-64 overflow-auto rounded-md border p-3 text-xs break-all whitespace-pre-wrap'>
        {text || '-'}
      </pre>
    </div>
  )
}

function ChatLogDetailDialog({
  log,
  open,
  onOpenChange,
}: {
  log: ChatLog | null
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()

  if (!log) return null

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('Chat log details')}
      description={t('Request and response payload for this chat log entry.')}
      contentClassName='sm:max-w-3xl'
      contentHeight='auto'
      bodyClassName='space-y-4'
    >
      <ScrollArea className='max-h-[70vh] pr-2'>
        <div className='space-y-4 py-1'>
          <div className='grid grid-cols-1 gap-3 text-sm sm:grid-cols-2'>
            <div>
              <div className='text-muted-foreground text-xs'>{t('Time')}</div>
              <div>{formatTimestampToDate(log.created_at)}</div>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>
                {t('Request ID')}
              </div>
              <div className='font-mono text-xs break-all'>
                {log.request_id || '-'}
              </div>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>
                {t('User ID')}
              </div>
              <div>{log.user_id || '-'}</div>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>{t('Group')}</div>
              <div className='font-mono'>{log.group || '-'}</div>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>{t('Model')}</div>
              <div className='font-mono text-xs break-all'>
                {log.origin_model || '-'}
                {log.upstream_model && log.upstream_model !== log.origin_model
                  ? ` → ${log.upstream_model}`
                  : ''}
              </div>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>
                {t('Channel')}
              </div>
              <div>
                {log.channel_name || '-'}
                {log.channel_id ? ` (#${log.channel_id})` : ''}
              </div>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>
                {t('Latency')}
              </div>
              <div>
                {Number.isFinite(log.latency_ms) ? `${log.latency_ms} ms` : '-'}
              </div>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>{t('Stream')}</div>
              <div>{log.is_stream ? t('Yes') : t('No')}</div>
            </div>
          </div>
          <BodyPreview label={t('Request body')} body={log.request_body} />
          <BodyPreview label={t('Response body')} body={log.response_body} />
        </div>
      </ScrollArea>
    </Dialog>
  )
}

export function ChatLogsTable() {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [pageSize] = useState(DEFAULT_PAGE_SIZE)
  const [channelIdInput, setChannelIdInput] = useState('')
  const [groupInput, setGroupInput] = useState('')
  const [modelInput, setModelInput] = useState('')
  const [applied, setApplied] = useState({
    channel_id: 0,
    group: '',
    model: '',
  })
  const [selected, setSelected] = useState<ChatLog | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)

  const query = useQuery({
    queryKey: [
      'chat-logs',
      page,
      pageSize,
      applied.channel_id,
      applied.group,
      applied.model,
    ],
    queryFn: () =>
      getChatLogs({
        page,
        page_size: pageSize,
        channel_id: applied.channel_id || undefined,
        group: applied.group || undefined,
        model: applied.model || undefined,
      }),
  })

  const logs = query.data?.data ?? []
  const total = query.data?.total ?? 0
  const totalPages = Math.max(1, Math.ceil(total / pageSize))

  const statusMessage = useMemo(() => {
    if (query.isError) {
      return query.error instanceof Error
        ? query.error.message
        : t('Failed to load chat logs')
    }
    if (query.data && !query.data.success) {
      return query.data.message || t('Failed to load chat logs')
    }
    return null
  }, [query.data, query.error, query.isError, t])

  const applyFilters = () => {
    const channelId = Number.parseInt(channelIdInput.trim(), 10)
    setApplied({
      channel_id: Number.isFinite(channelId) && channelId > 0 ? channelId : 0,
      group: groupInput.trim(),
      model: modelInput.trim(),
    })
    setPage(1)
  }

  const resetFilters = () => {
    setChannelIdInput('')
    setGroupInput('')
    setModelInput('')
    setApplied({ channel_id: 0, group: '', model: '' })
    setPage(1)
  }

  return (
    <div className='flex h-full min-h-0 flex-col gap-4'>
      <div className='flex flex-col gap-3 rounded-lg border p-3 sm:flex-row sm:flex-wrap sm:items-end'>
        <div className='space-y-1.5'>
          <Label htmlFor='chat-log-channel'>{t('Channel ID')}</Label>
          <Input
            id='chat-log-channel'
            value={channelIdInput}
            onChange={(e) => setChannelIdInput(e.target.value)}
            placeholder={t('Channel ID')}
            className='w-full sm:w-32'
            inputMode='numeric'
          />
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='chat-log-group'>{t('Group')}</Label>
          <Input
            id='chat-log-group'
            value={groupInput}
            onChange={(e) => setGroupInput(e.target.value)}
            placeholder={t('Group')}
            className='w-full sm:w-36'
          />
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='chat-log-model'>{t('Model')}</Label>
          <Input
            id='chat-log-model'
            value={modelInput}
            onChange={(e) => setModelInput(e.target.value)}
            placeholder={t('Model')}
            className='w-full sm:w-44'
          />
        </div>
        <div className='flex flex-wrap gap-2'>
          <Button type='button' onClick={applyFilters}>
            <Search className='size-4' />
            {t('Search')}
          </Button>
          <Button type='button' variant='outline' onClick={resetFilters}>
            {t('Clear Filters')}
          </Button>
          <Button
            type='button'
            variant='outline'
            onClick={() => void query.refetch()}
            disabled={query.isFetching}
          >
            <RefreshCw
              className={`size-4 ${query.isFetching ? 'animate-spin' : ''}`}
            />
            {t('Refresh')}
          </Button>
        </div>
      </div>

      {query.isLoading && <LoadingState />}
      {!query.isLoading && Boolean(statusMessage) && (
        <ErrorState
          title={t('Failed to load chat logs')}
          description={statusMessage ?? undefined}
          onRetry={() => void query.refetch()}
        />
      )}
      {!query.isLoading && !statusMessage && logs.length === 0 && (
        <EmptyState
          title={t('No chat logs')}
          description={t(
            'No chat logs match the current filters. Recording requires CHAT_LOG_ENABLED=true.'
          )}
        />
      )}
      {!query.isLoading && !statusMessage && logs.length > 0 && (
        <>
          <div className='min-h-0 flex-1 overflow-auto rounded-md border'>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className='w-[150px]'>{t('Time')}</TableHead>
                  <TableHead>{t('Model')}</TableHead>
                  <TableHead className='w-[120px]'>{t('Channel')}</TableHead>
                  <TableHead className='w-[90px]'>{t('Group')}</TableHead>
                  <TableHead className='w-[80px]'>{t('User ID')}</TableHead>
                  <TableHead className='w-[90px]'>{t('Latency')}</TableHead>
                  <TableHead className='w-[70px]'>{t('Stream')}</TableHead>
                  <TableHead className='w-[80px]'>{t('Actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {logs.map((log) => (
                  <TableRow key={log.id}>
                    <TableCell className='text-xs whitespace-nowrap'>
                      {formatTimestampToDate(log.created_at)}
                    </TableCell>
                    <TableCell>
                      <div className='max-w-[220px] truncate font-mono text-xs'>
                        {log.origin_model || '-'}
                      </div>
                    </TableCell>
                    <TableCell>
                      <div className='max-w-[120px] truncate text-xs'>
                        {log.channel_name || `#${log.channel_id || '-'}`}
                      </div>
                    </TableCell>
                    <TableCell className='font-mono text-xs'>
                      {log.group || '-'}
                    </TableCell>
                    <TableCell className='text-xs'>
                      {log.user_id || '-'}
                    </TableCell>
                    <TableCell className='text-xs'>
                      {Number.isFinite(log.latency_ms)
                        ? `${log.latency_ms} ms`
                        : '-'}
                    </TableCell>
                    <TableCell>
                      {log.is_stream ? (
                        <Badge variant='secondary'>{t('Yes')}</Badge>
                      ) : (
                        <Badge variant='outline'>{t('No')}</Badge>
                      )}
                    </TableCell>
                    <TableCell>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        className='h-8 px-2'
                        onClick={() => {
                          setSelected(log)
                          setDetailOpen(true)
                        }}
                        title={t('View details')}
                      >
                        <Eye className='size-4' />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>

          <div className='text-muted-foreground flex flex-wrap items-center justify-between gap-2 text-sm'>
            <span>{t('Total {{count}}', { count: total })}</span>
            <div className='flex items-center gap-2'>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={page <= 1 || query.isFetching}
                onClick={() => setPage((p) => Math.max(1, p - 1))}
              >
                {t('Previous')}
              </Button>
              <span>
                {page} / {totalPages}
              </span>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={page >= totalPages || query.isFetching}
                onClick={() => setPage((p) => p + 1)}
              >
                {t('Next')}
              </Button>
            </div>
          </div>
        </>
      )}

      <ChatLogDetailDialog
        log={selected}
        open={detailOpen}
        onOpenChange={setDetailOpen}
      />
    </div>
  )
}
