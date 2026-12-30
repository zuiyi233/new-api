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
import { Download } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'

import {
  REGISTRATION_CODE_EXPORT_ALL_COLUMNS_ORDER,
  REGISTRATION_CODE_EXPORT_CODE_ONLY_COLUMNS,
  REGISTRATION_CODE_EXPORT_COLUMN_MAP,
  REGISTRATION_CODE_EXPORT_COMMON_COLUMNS,
  type RegistrationCodeExportColumnKey,
} from '../lib'

type ExportColumnsDropdownProps = {
  value: RegistrationCodeExportColumnKey[]
  onChange: (next: RegistrationCodeExportColumnKey[]) => void
}

export function ExportColumnsDropdown(props: ExportColumnsDropdownProps) {
  const { t } = useTranslation()
  const selected = new Set(props.value)

  const toggleColumn = (key: RegistrationCodeExportColumnKey) => {
    if (selected.has(key)) {
      if (selected.size === 1) return
      props.onChange(props.value.filter((item) => item !== key))
      return
    }
    props.onChange([...props.value, key])
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<Button type='button' variant='outline' size='sm' />}
      >
        <Download className='h-4 w-4' />
        {t('Export columns')}
      </DropdownMenuTrigger>
      <DropdownMenuContent align='end' className='w-72'>
        <DropdownMenuLabel>{t('Select export columns')}</DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onSelect={(event) => {
            event.preventDefault()
            props.onChange([...REGISTRATION_CODE_EXPORT_CODE_ONLY_COLUMNS])
          }}
        >
          {t('Code only')}
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={(event) => {
            event.preventDefault()
            props.onChange([...REGISTRATION_CODE_EXPORT_COMMON_COLUMNS])
          }}
        >
          {t('Common fields')}
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={(event) => {
            event.preventDefault()
            props.onChange([...REGISTRATION_CODE_EXPORT_ALL_COLUMNS_ORDER])
          }}
        >
          {t('All fields')}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        {REGISTRATION_CODE_EXPORT_ALL_COLUMNS_ORDER.map((columnKey) => (
          <DropdownMenuCheckboxItem
            key={columnKey}
            checked={selected.has(columnKey)}
            onCheckedChange={() => toggleColumn(columnKey)}
          >
            {REGISTRATION_CODE_EXPORT_COLUMN_MAP[columnKey].label}
          </DropdownMenuCheckboxItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
