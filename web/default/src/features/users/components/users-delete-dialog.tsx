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
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { deleteUser } from '../api'
import { ERROR_MESSAGES } from '../constants'
import { getUserActionMessage } from '../lib'
import { useSecureUserWrite } from '../hooks/use-secure-user-write'
import { useUsers } from './users-provider'

export function UsersDeleteDialog() {
  const { t } = useTranslation()
  const { open, setOpen, currentRow, triggerRefresh } = useUsers()
  const [isDeleting, setIsDeleting] = useState(false)
  const verification = useSecureUserWrite()
  const userId = currentRow?.id

  const handleDelete = async () => {
    if (!userId) return

    setIsDeleting(true)
    try {
      // LOCAL-ADAPT: rc.41 删除用户强制 step-up proof（scope admin.user.delete，
      // context 绑定 user_id）；403 时自动拉起验证并携带 proof 重放。
      await verification.runWithProof(
        (proof) =>
          deleteUser(userId, proof).then((result) => {
            if (result.success) {
              toast.success(t(getUserActionMessage('delete')))
              setOpen(null)
              triggerRefresh()
            } else {
              toast.error(result.message || t(ERROR_MESSAGES.DELETE_FAILED))
            }
            return result
          }),
        {
          scope: 'admin.user.delete',
          context: { user_id: userId },
          preferredMethod: '2fa',
          title: t('Security verification'),
          description: t('Confirm your identity to delete this user.'),
        }
      )
    } catch (_error) {
      toast.error(t(ERROR_MESSAGES.UNEXPECTED))
    } finally {
      setIsDeleting(false)
    }
  }

  return (
    <AlertDialog
      open={open === 'delete'}
      onOpenChange={(open) => !open && setOpen(null)}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('Are you sure?')}</AlertDialogTitle>
          <AlertDialogDescription>
            {t('This will permanently delete user')}{' '}
            <span className='font-semibold'>{currentRow?.username}</span>
            {t('. This action cannot be undone.')}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={isDeleting}>
            {t('Cancel')}
          </AlertDialogCancel>
          <AlertDialogAction
            onClick={handleDelete}
            disabled={isDeleting}
            className='bg-destructive text-destructive-foreground hover:bg-destructive/90'
          >
            {isDeleting ? 'Deleting...' : 'Delete'}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>

      {/* LOCAL-ADAPT: 删除操作的 step-up 验证对话框（proof 签发）。 */}
      <SecureVerificationDialog
        open={verification.open}
        onOpenChange={(open) => {
          if (!open) {
            verification.cancel()
          }
        }}
        methods={verification.methods}
        state={verification.state}
        onVerify={async (method, code) => {
          await verification.executeVerification(method, code)
        }}
        onCancel={verification.cancel}
        onCodeChange={verification.setCode}
        onMethodChange={verification.switchMethod}
      />
    </AlertDialog>
  )
}
