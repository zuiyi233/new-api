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

import type { SubscriptionCode, SubscriptionCodesDialogType } from '../types'

type SubscriptionCodesContextType = {
  open: SubscriptionCodesDialogType | null
  setOpen: (str: SubscriptionCodesDialogType | null) => void
  currentRow: SubscriptionCode | null
  setCurrentRow: (row: SubscriptionCode | null) => void
  refreshTrigger: number
  triggerRefresh: () => void
  currentPageDataRef: RefObject<SubscriptionCode[]>
}

const SubscriptionCodesContext =
  createContext<SubscriptionCodesContextType | null>(null)

export function SubscriptionCodesProvider(props: { children: ReactNode }) {
  const [open, setOpen] = useDialogState<SubscriptionCodesDialogType>(null)
  const [currentRow, setCurrentRow] = useState<SubscriptionCode | null>(null)
  const [refreshTrigger, setRefreshTrigger] = useState(0)
  const currentPageDataRef = useRef<SubscriptionCode[]>([])

  const triggerRefresh = () => setRefreshTrigger((prev) => prev + 1)

  return (
    <SubscriptionCodesContext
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
    </SubscriptionCodesContext>
  )
}

// eslint-disable-next-line react-refresh/only-export-components
export function useSubscriptionCodes() {
  const context = useContext(SubscriptionCodesContext)
  if (!context) {
    throw new Error(
      'useSubscriptionCodes has to be used within <SubscriptionCodesProvider>'
    )
  }
  return context
}
