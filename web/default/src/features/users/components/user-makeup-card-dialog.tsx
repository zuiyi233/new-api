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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { grantUserMakeupCards } from '../api'

interface UserMakeupCardDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  userId: number
  username: string
  onSuccess: () => void
}

export function UserMakeupCardDialog(props: UserMakeupCardDialogProps) {
  const { t } = useTranslation()
  const [count, setCount] = useState('1')
  const [reason, setReason] = useState('')
  const [loading, setLoading] = useState(false)

  const reset = () => {
    setCount('1')
    setReason('')
  }

  const handleConfirm = async () => {
    const countValue = Math.floor(Number(count))
    if (!Number.isFinite(countValue) || countValue <= 0 || countValue > 1000) {
      toast.error(t('Makeup card count must be between 1 and 1000'))
      return
    }

    setLoading(true)
    try {
      const result = await grantUserMakeupCards({
        id: props.userId,
        action: 'grant_makeup_card',
        value: countValue,
        reason: reason.trim(),
      })
      if (result.success) {
        toast.success(t('Makeup cards granted successfully'))
        reset()
        props.onOpenChange(false)
        props.onSuccess()
      } else {
        toast.error(result.message || t('Failed to grant makeup cards'))
      }
    } catch (e: unknown) {
      toast.error(
        e instanceof Error ? e.message : t('Failed to grant makeup cards')
      )
    } finally {
      setLoading(false)
    }
  }

  const handleCancel = () => {
    reset()
    props.onOpenChange(false)
  }

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('Grant Makeup Cards')}</DialogTitle>
          <DialogDescription>
            {t('Grant makeup cards to user {{username}} (ID {{id}}).', {
              username: props.username,
              id: props.userId,
            })}
          </DialogDescription>
        </DialogHeader>
        <div className='space-y-4'>
          <div className='space-y-2'>
            <Label>{t('Makeup card count')}</Label>
            <Input
              type='number'
              min={1}
              max={1000}
              step={1}
              value={count}
              onChange={(e) => setCount(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') handleConfirm()
              }}
            />
          </div>
          <div className='space-y-2'>
            <Label>{t('Remark')}</Label>
            <Textarea
              value={reason}
              maxLength={64}
              placeholder={t('For example: customer compensation, outage compensation, campaign reward')}
              onChange={(e) => setReason(e.target.value)}
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant='outline' onClick={handleCancel}>
            {t('Cancel')}
          </Button>
          <Button onClick={handleConfirm} disabled={loading}>
            {loading ? t('Processing...') : t('Confirm')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
