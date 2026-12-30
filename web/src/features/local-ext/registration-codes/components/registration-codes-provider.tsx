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
import {
  createContext,
  useContext,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react'

import useDialogState from '@/hooks/use-dialog'

import type { RegistrationCode, RegistrationCodesDialogType } from '../types'

type RegistrationCodesContextType = {
  open: RegistrationCodesDialogType | null
  setOpen: (str: RegistrationCodesDialogType | null) => void
  currentRow: RegistrationCode | null
  setCurrentRow: (row: RegistrationCode | null) => void
  refreshTrigger: number
  triggerRefresh: () => void
  currentPageDataRef: RefObject<RegistrationCode[]>
}

const RegistrationCodesContext =
  createContext<RegistrationCodesContextType | null>(null)

export function RegistrationCodesProvider(props: { children: ReactNode }) {
  const [open, setOpen] = useDialogState<RegistrationCodesDialogType>(null)
  const [currentRow, setCurrentRow] = useState<RegistrationCode | null>(null)
  const [refreshTrigger, setRefreshTrigger] = useState(0)
  const currentPageDataRef = useRef<RegistrationCode[]>([])

  const triggerRefresh = () => setRefreshTrigger((prev) => prev + 1)

  return (
    <RegistrationCodesContext
      value={{
        open,
        setOpen,
        currentRow,
        setCurrentRow,
        refreshTrigger,
        triggerRefresh,
        currentPageDataRef,
      }}
    >
      {props.children}
    </RegistrationCodesContext>
  )
}

// eslint-disable-next-line react-refresh/only-export-components
export function useRegistrationCodes() {
  const context = useContext(RegistrationCodesContext)
  if (!context) {
    throw new Error(
      'useRegistrationCodes has to be used within <RegistrationCodesProvider>'
    )
  }
  return context
}
