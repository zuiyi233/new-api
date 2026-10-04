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
import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Pencil, Plus, Search, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { getGroups } from '@/features/users/api'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { safeJsonParseWithValidation } from '../utils/json-parser'
import { isObjectRecord } from '../utils/json-validators'
import {
  GroupRequestLimitDialog,
  type GroupRequestLimitEntryData,
} from './group-request-limit-dialog'

type GroupRequestLimitEditorProps = {
  value: string
  onChange: (value: string) => void
}

type GroupRequestLimitEntry = GroupRequestLimitEntryData

type RawGroupRequestLimit = {
  enabled?: unknown
  concurrency?: unknown
  requests_per_minute?: unknown
  queue_wait_ms?: unknown
}

function parseEntries(value: string): GroupRequestLimitEntry[] {
  if (!value || value.trim() === '') return []

  const parsed = safeJsonParseWithValidation<Record<string, unknown>>(value, {
    fallback: {},
    validator: isObjectRecord,
    validatorMessage: 'Group request limits must be a JSON object',
    context: 'group request limits',
  })

  return Object.entries(parsed)
    .map(([groupName, raw]) => {
      if (!isObjectRecord(raw)) return null
      const limit = raw as RawGroupRequestLimit
      if (
        typeof limit.concurrency !== 'number' ||
        typeof limit.requests_per_minute !== 'number' ||
        typeof limit.queue_wait_ms !== 'number'
      ) {
        return null
      }
      return {
        groupName,
        enabled: typeof limit.enabled === 'boolean' ? limit.enabled : true,
        concurrency: limit.concurrency,
        requestsPerMinute: limit.requests_per_minute,
        queueWaitMs: limit.queue_wait_ms,
      }
    })
    .filter((item): item is GroupRequestLimitEntry => item !== null)
}

function serializeEntries(entries: GroupRequestLimitEntry[]) {
  const payload = Object.fromEntries(
    entries
      .slice()
      .sort((a, b) => a.groupName.localeCompare(b.groupName))
      .map((entry) => [
        entry.groupName,
        {
          enabled: entry.enabled,
          concurrency: entry.concurrency,
          requests_per_minute: entry.requestsPerMinute,
          queue_wait_ms: entry.queueWaitMs,
        },
      ])
  )
  return JSON.stringify(payload, null, 2)
}

export function GroupRequestLimitEditor({
  value,
  onChange,
}: GroupRequestLimitEditorProps) {
  const { t } = useTranslation()
  const [searchText, setSearchText] = useState('')
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editData, setEditData] = useState<GroupRequestLimitEntry | null>(null)
  const { data: groupsData } = useQuery({
    queryKey: ['groups'],
    queryFn: getGroups,
    staleTime: 5 * 60 * 1000,
  })

  const entries = useMemo(() => parseEntries(value), [value])
  const groups = groupsData?.data || []

  const filteredEntries = useMemo(() => {
    if (!searchText) return entries
    const lowerSearch = searchText.toLowerCase()
    return entries.filter((entry) =>
      entry.groupName.toLowerCase().includes(lowerSearch)
    )
  }, [entries, searchText])

  const handleSave = (data: GroupRequestLimitEntryData) => {
    const nextEntries = entries.filter((entry) =>
      editData ? entry.groupName !== editData.groupName : entry.groupName !== data.groupName
    )
    nextEntries.push(data)
    onChange(serializeEntries(nextEntries))
  }

  const handleDelete = (groupName: string) => {
    onChange(serializeEntries(entries.filter((entry) => entry.groupName !== groupName)))
  }

  return (
    <div className='space-y-4'>
      <div className='flex items-center gap-4'>
        <div className='relative flex-1'>
          <Search className='text-muted-foreground absolute top-2.5 left-2.5 h-4 w-4' />
          <Input
            placeholder={t('Search group names...')}
            value={searchText}
            onChange={(e) => setSearchText(e.target.value)}
            className='pl-9'
          />
        </div>
        <Button
          type='button'
          onClick={() => {
            setEditData(null)
            setDialogOpen(true)
          }}
        >
          <Plus className='mr-2 h-4 w-4' />
          {t('Add group')}
        </Button>
      </div>

      {filteredEntries.length === 0 ? (
        <div className='text-muted-foreground rounded-lg border border-dashed p-8 text-center'>
          {searchText
            ? t('No groups match your search')
            : t('No group-specific limits yet')}
        </div>
      ) : (
        <div className='rounded-md border'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Group to limit')}</TableHead>
                <TableHead>{t('Status')}</TableHead>
                <TableHead className='text-right'>
                  {t('Maximum concurrent requests')}
                </TableHead>
                <TableHead className='text-right'>
                  {t('Maximum requests per minute')}
                </TableHead>
                <TableHead className='text-right'>
                  {t('Maximum queue wait')}
                </TableHead>
                <TableHead className='text-right'>{t('Actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredEntries.map((entry) => (
                <TableRow key={entry.groupName}>
                  <TableCell className='font-medium'>
                    {entry.groupName}
                  </TableCell>
                  <TableCell>
                    <Badge variant={entry.enabled ? 'default' : 'secondary'}>
                      {entry.enabled ? t('Enabled') : t('Disabled')}
                    </Badge>
                  </TableCell>
                  <TableCell className='text-right font-mono'>
                    {entry.concurrency.toLocaleString()}
                  </TableCell>
                  <TableCell className='text-right font-mono'>
                    {entry.requestsPerMinute === 0
                      ? t('Unlimited')
                      : entry.requestsPerMinute.toLocaleString()}
                  </TableCell>
                  <TableCell className='text-right font-mono'>
                    {Math.round(entry.queueWaitMs / 1000).toLocaleString()}{' '}
                    {t('seconds')}
                  </TableCell>
                  <TableCell className='text-right'>
                    <div className='flex justify-end gap-2'>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        onClick={() => {
                          setEditData(entry)
                          setDialogOpen(true)
                        }}
                      >
                        <Pencil className='h-4 w-4' />
                      </Button>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        onClick={() => handleDelete(entry.groupName)}
                      >
                        <Trash2 className='h-4 w-4' />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <GroupRequestLimitDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        onSave={handleSave}
        groups={groups}
        editData={editData}
      />
    </div>
  )
}
