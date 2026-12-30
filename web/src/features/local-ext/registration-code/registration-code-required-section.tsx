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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import { SettingsSection } from '../settings/lib/settings-section'
import {
  getRegistrationCodeRequired,
  updateRegistrationCodeRequired,
} from './api'

const REGISTRATION_CODE_REQUIRED_QUERY_KEY = [
  'ext-registration-code-required',
] as const

export function RegistrationCodeRequiredSection() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const requiredQuery = useQuery({
    queryKey: REGISTRATION_CODE_REQUIRED_QUERY_KEY,
    queryFn: getRegistrationCodeRequired,
    retry: false,
  })
  const updateMutation = useMutation({
    mutationFn: updateRegistrationCodeRequired,
    onSuccess: (res, required) => {
      if (!res.success) {
        toast.error(
          res.message || t('Failed to update registration code requirement')
        )
        return
      }
      queryClient.setQueryData(REGISTRATION_CODE_REQUIRED_QUERY_KEY, required)
      queryClient.invalidateQueries({
        queryKey: REGISTRATION_CODE_REQUIRED_QUERY_KEY,
      })
      toast.success(t('Registration code requirement updated'))
    },
    onError: (error: Error) => {
      toast.error(
        error.message || t('Failed to update registration code requirement')
      )
    },
  })

  return (
    <SettingsSection
      title={t('Registration Code Required')}
      description={t(
        'When enabled, new users must provide a valid registration code to sign up.'
      )}
    >
      <div className='flex items-center justify-between gap-4'>
        <div className='grid gap-1'>
          <Label htmlFor='registration-code-required-switch'>
            {t('Require registration code')}
          </Label>
          <p className='text-muted-foreground text-sm'>
            {t(
              'The sign-up page asks for a registration code and the server rejects registrations without one.'
            )}
          </p>
        </div>
        <Switch
          id='registration-code-required-switch'
          checked={requiredQuery.data ?? false}
          disabled={requiredQuery.isLoading || updateMutation.isPending}
          onCheckedChange={(checked) => updateMutation.mutate(checked)}
        />
      </div>
    </SettingsSection>
  )
}
