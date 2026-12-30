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
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { formatTimestampToDate } from '@/lib/format'
import { createServerError } from '@/lib/server-error-message'

import {
  confirmCompensationTask,
  dismissCompensationTask,
  executeCompensationTask,
} from '../api'
import {
  CompensationEvidencePanel,
  CompensationWarningBanner,
} from './evidence-panel'
import type { CompensationTask, CompensationTaskList } from '../types'
import {
  getCompensationStatusMeta,
  parseCompensationEvidence,
} from '../utils'

type TaskDialogProps = {
  task: CompensationTask | null
  open: boolean
  onOpenChange: (open: boolean) => void
  onChanged: () => void
}

function formatOptionalTime(timestamp?: number): string {
  if (!timestamp || timestamp <= 0) return '-'
  return formatTimestampToDate(timestamp)
}

export function CompensationDetailDialog(props: TaskDialogProps) {
  const { t } = useTranslation()
  const task = props.task
  if (!task) return null
  const meta = getCompensationStatusMeta(task.status)
  const evidence = parseCompensationEvidence(task.evidence)
  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Evidence preview')}
      description={`#${task.id} · ${task.request_id}`}
      contentClassName='sm:max-w-3xl'
      bodyClassName='space-y-4'
      footer={
        <Button type='button' variant='outline' onClick={() => props.onOpenChange(false)}>
          {t('Close')}
        </Button>
      }
    >
      <div className='flex flex-wrap items-center gap-2 text-sm'>
        <StatusBadge label={t(meta.labelKey)} variant={meta.variant} copyable={false} />
        <span className='text-muted-foreground'>
          {t('User ID')}: {task.user_id}
        </span>
        <span className='text-muted-foreground'>
          {t('Amount')}: {task.amount}
        </span>
        <span className='text-muted-foreground'>
          {t('Created At')}: {formatOptionalTime(task.created_at)}
        </span>
        <span className='text-muted-foreground'>
          {t('Updated At')}: {formatOptionalTime(task.updated_at)}
        </span>
        {task.executed_at > 0 ? (
          <span className='text-muted-foreground'>
            {t('Executed At')}: {formatOptionalTime(task.executed_at)} (#{task.executed_by})
          </span>
        ) : null}
      </div>
      {task.notes ? (
        <div className='text-sm'>
          <span className='text-muted-foreground'>{t('Notes')}: </span>
          {task.notes}
        </div>
      ) : null}
      {task.last_error ? (
        <div className='border-destructive/40 bg-destructive/10 text-destructive rounded-lg border p-3 text-sm'>
          <p className='font-medium'>{t('Execution error')}</p>
          <p className='mt-1 font-mono text-xs break-all whitespace-pre-wrap'>
            {task.last_error}
          </p>
        </div>
      ) : null}
      <CompensationEvidencePanel evidence={evidence} raw={task.evidence} />
    </Dialog>
  )
}

export function ConfirmAmountDialog(props: TaskDialogProps) {
  const { t } = useTranslation()
  const [amount, setAmount] = useState('')
  const [notes, setNotes] = useState('')
  const [verified, setVerified] = useState(false)

  const mutation = useMutation({
    mutationFn: async () => {
      if (!props.task) throw new Error(t('Compensation task is missing'))
      const parsed = Number(amount)
      if (!/^\d+$/.test(amount.trim()) || !Number.isSafeInteger(parsed) || parsed <= 0) {
        throw new Error(t('Amount must be a positive integer.'))
      }
      if (!verified) {
        throw new Error(t('Please confirm the verification checkbox.'))
      }
      const res = await confirmCompensationTask(props.task.id, {
        amount: parsed,
        notes: notes.trim(),
      })
      if (!res.success) {
        throw createServerError(res, t('Failed to confirm compensation'))
      }
      return res
    },
    onSuccess: () => {
      toast.success(t('Compensation confirmed'))
      props.onChanged()
      props.onOpenChange(false)
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to confirm compensation'))
    },
  })

  const task = props.task
  if (!task) return null
  const evidence = parseCompensationEvidence(task.evidence)

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Confirm compensation amount')}
      description={t(
        'Enter the wallet quota amount to credit after checking the billing history. This only credits wallet quota and does not restore subscriptions or tokens.'
      )}
      contentClassName='sm:max-w-2xl'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={mutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            onClick={() => mutation.mutate()}
            disabled={mutation.isPending}
          >
            {mutation.isPending ? t('Processing...') : t('Confirm amount')}
          </Button>
        </>
      }
    >
      <div className='text-sm'>
        <span className='font-medium'>#{task.id}</span> · {task.request_id} ·{' '}
        {t('User ID')}: {task.user_id}
      </div>
      <CompensationWarningBanner warning={evidence?.review_warning} />
      <div className='grid gap-2'>
        <Label htmlFor='billing-guard-amount'>{t('Amount (quota)')}</Label>
        <Input
          id='billing-guard-amount'
          inputMode='numeric'
          value={amount}
          onChange={(event) => setAmount(event.target.value)}
          placeholder={t('Enter a positive integer amount')}
        />
      </div>
      <div className='grid gap-2'>
        <Label htmlFor='billing-guard-confirm-notes'>{t('Notes')}</Label>
        <Textarea
          id='billing-guard-confirm-notes'
          value={notes}
          onChange={(event) => setNotes(event.target.value)}
          placeholder={t('Optional notes')}
        />
      </div>
      <label className='flex items-start gap-2 text-sm'>
        <Checkbox
          checked={verified}
          onCheckedChange={(value) => setVerified(Boolean(value))}
          className='mt-0.5'
        />
        <span>
          {t(
            "I have verified the user's billing history and understand this only credits wallet quota."
          )}
        </span>
      </label>
    </Dialog>
  )
}

export function ExecuteCompensationDialog(props: TaskDialogProps) {
  const { t } = useTranslation()
  const [notes, setNotes] = useState('')
  const [confirmed, setConfirmed] = useState(false)

  const mutation = useMutation({
    mutationFn: async () => {
      if (!props.task) throw new Error(t('Compensation task is missing'))
      if (!confirmed) {
        throw new Error(t('Please confirm the verification checkbox.'))
      }
      const res = await executeCompensationTask(props.task.id, {
        notes: notes.trim(),
      })
      if (!res.success) {
        throw createServerError(res, t('Failed to execute compensation'))
      }
      return res
    },
    onSuccess: () => {
      toast.success(t('Compensation executed'))
      props.onChanged()
      props.onOpenChange(false)
    },
    onError: (error: Error) => {
      props.onChanged()
      const message = error.message || ''
      if (message.toLowerCase().includes('outcome unknown')) {
        toast.error(
          t(
            'Compensation settlement outcome is unknown. The task is marked unknown and must be verified manually; do not retry automatically.'
          )
        )
        return
      }
      toast.error(message || t('Failed to execute compensation'))
    },
  })

  const task = props.task
  if (!task) return null
  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Execute compensation')}
      description={t(
        'This action credits the wallet through the settlement path and cannot be automatically undone. Confirm the user has not already been refunded.'
      )}
      contentClassName='sm:max-w-2xl'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={mutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            variant='destructive'
            onClick={() => mutation.mutate()}
            disabled={mutation.isPending || !confirmed}
          >
            {mutation.isPending ? t('Processing...') : t('Execute compensation')}
          </Button>
        </>
      }
    >
      <div className='grid gap-1 rounded-lg border p-3 text-sm'>
        <p>
          <span className='font-medium'>#{task.id}</span> · {task.request_id}
        </p>
        <p>
          {t('User ID')}: {task.user_id} · {t('Amount')}:{' '}
          <span className='font-mono font-medium'>{task.amount}</span>
        </p>
      </div>
      <CompensationWarningBanner />
      <div className='grid gap-2'>
        <Label htmlFor='billing-guard-execute-notes'>{t('Notes')}</Label>
        <Textarea
          id='billing-guard-execute-notes'
          value={notes}
          onChange={(event) => setNotes(event.target.value)}
          placeholder={t('Optional notes')}
        />
      </div>
      <label className='flex items-start gap-2 text-sm'>
        <Checkbox
          checked={confirmed}
          onCheckedChange={(value) => setConfirmed(Boolean(value))}
          className='mt-0.5'
        />
        <span>
          {t(
            'I understand this credits wallet quota only and duplicate compensation requires manual recovery.'
          )}
        </span>
      </label>
    </Dialog>
  )
}

export function DismissCompensationDialog(props: TaskDialogProps) {
  const { t } = useTranslation()
  const [notes, setNotes] = useState('')

  const mutation = useMutation({
    mutationFn: async () => {
      if (!props.task) throw new Error(t('Compensation task is missing'))
      const res = await dismissCompensationTask(props.task.id, {
        notes: notes.trim(),
      })
      if (!res.success) {
        throw createServerError(res, t('Failed to dismiss compensation'))
      }
      return res
    },
    onSuccess: () => {
      toast.success(t('Candidate dismissed'))
      props.onChanged()
      props.onOpenChange(false)
    },
    onError: (error: Error) => {
      toast.error(error.message || t('Failed to dismiss compensation'))
    },
  })

  const task = props.task
  if (!task) return null
  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Dismiss candidate')}
      description={t('Dismiss this candidate without crediting the wallet?')}
      contentClassName='sm:max-w-xl'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={mutation.isPending}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            variant='destructive'
            onClick={() => mutation.mutate()}
            disabled={mutation.isPending}
          >
            {mutation.isPending ? t('Processing...') : t('Dismiss')}
          </Button>
        </>
      }
    >
      <div className='text-sm'>
        <span className='font-medium'>#{task.id}</span> · {task.request_id}
      </div>
      <div className='grid gap-2'>
        <Label htmlFor='billing-guard-dismiss-notes'>{t('Notes')}</Label>
        <Textarea
          id='billing-guard-dismiss-notes'
          value={notes}
          onChange={(event) => setNotes(event.target.value)}
          placeholder={t('Optional notes')}
        />
      </div>
    </Dialog>
  )
}

export type { CompensationTaskList }
