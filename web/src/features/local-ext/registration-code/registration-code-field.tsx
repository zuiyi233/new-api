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
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

type RegistrationCodeFieldProps = {
  required: boolean
  value: string
  onChange: (value: string) => void
}

export function RegistrationCodeField(props: RegistrationCodeFieldProps) {
  const { t } = useTranslation()

  if (!props.required) {
    return null
  }

  return (
    <div className='grid gap-2'>
      <Label htmlFor='sign-up-registration-code'>
        {t('Registration Code')}
      </Label>
      <Input
        id='sign-up-registration-code'
        value={props.value}
        onChange={(event) => props.onChange(event.target.value)}
        placeholder={t('Enter registration code')}
        autoComplete='off'
        required
      />
    </div>
  )
}
