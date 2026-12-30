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
import { useNavigate, useSearch } from '@tanstack/react-router'
import { useMemo } from 'react'

import {
  useTableUrlState,
  type NavigateFn,
} from '@/hooks/use-table-url-state'

type LocalTableUrlStateOptions = Omit<
  Parameters<typeof useTableUrlState>[0],
  'search' | 'navigate'
>

export function useLocalTableUrlState(options: LocalTableUrlStateOptions) {
  const search = useSearch({ strict: false }) as unknown as Record<
    string,
    unknown
  >
  const navigate = useNavigate()

  const navigateFn = useMemo<NavigateFn>(
    () => (opts) => {
      void navigate({
        search: opts.search as never,
        replace: opts.replace,
      }).catch(() => {})
    },
    [navigate]
  )

  const tableState = useTableUrlState({
    ...options,
    search,
    navigate: navigateFn,
  })

  return { ...tableState, search }
}
